package physics3d_test

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

func TestAllowedDOFsLinearAndAngularLocks(t *testing.T) {
	const dt = time.Second / 60

	t.Run("2.5D XY plane lock", func(t *testing.T) {
		w := physics3d.NewWorld()
		floor := w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 20, Y: 0.5, Z: 20}}),
			physics3d.Vec3{Y: -0.5},
		))
		_ = floor

		def := physics3d.NewDynamicBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
			physics3d.Vec3{X: 0, Y: 2.0, Z: 3.25},
			2.0,
		)
		def.AllowedDOFs = physics3d.DOFsPlaneXY
		def.Rot = physics3d.QuatFromAxisAngle(physics3d.Vec3{Z: 1}, 0.25)
		box := w.AddBody(def)

		// Apply a 3D off-center impulse with components on every axis.
		box.ApplyImpulseAtPoint(
			physics3d.Vec3{X: 3.0, Y: 1.0, Z: 9.0},
			box.Pos.Add(physics3d.Vec3{X: 0.4, Y: 0.3, Z: 0.4}),
		)
		if box.Vel.Z != 0 || box.AngVel.X != 0 || box.AngVel.Y != 0 {
			t.Fatalf("locked velocity leaked after ApplyImpulseAtPoint: Vel=%+v AngVel=%+v", box.Vel, box.AngVel)
		}
		if box.Vel.X == 0 || box.AngVel.Z == 0 {
			t.Fatalf("free XY-plane axes did not respond: Vel=%+v AngVel=%+v", box.Vel, box.AngVel)
		}

		for range 90 {
			w.Step(dt)
			if !(math.Abs(float64(box.Pos.Z-3.25)) <= 1e-5) {
				t.Fatalf("Z position drifted from 3.25 to %v", box.Pos.Z)
			}
			if box.Vel.Z != 0 || box.AngVel.X != 0 || box.AngVel.Y != 0 {
				t.Fatalf("locked velocity non-zero during step: Vel=%+v AngVel=%+v", box.Vel, box.AngVel)
			}
		}
		if !(box.Pos.X > 0.5) {
			t.Fatalf("expected free X translation, got Pos.X=%v", box.Pos.X)
		}
	})

	t.Run("upright yaw-only lock", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.Gravity = physics3d.Vec3{}
		def := physics3d.NewDynamicBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.6, Y: 1.0, Z: 0.4}}),
			physics3d.Vec3{},
			2.0,
		)
		def.AllowedDOFs = physics3d.LockAngularX | physics3d.LockAngularZ
		b := w.AddBody(def)
		b.ApplyImpulseAtPoint(physics3d.Vec3{X: 4, Y: 2, Z: 3}, physics3d.Vec3{X: 0.5, Y: 0.8, Z: 0.3})
		for range 30 {
			w.Step(dt)
		}
		if b.AngVel.X != 0 || b.AngVel.Z != 0 {
			t.Fatalf("expected X/Z angular velocity 0, got %+v", b.AngVel)
		}
		if !(math.Abs(float64(b.AngVel.Y)) >= 0.1) {
			t.Fatalf("expected non-zero yaw angular velocity, got %+v", b.AngVel)
		}
		up := b.Rot.RotateVec(physics3d.Vec3{Y: 1})
		if !(math.Abs(float64(up.Y-1)) <= 1e-4) {
			t.Fatalf("upright body tilted: local +Y -> %+v", up)
		}
	})

	t.Run("pinned spinner LockLinearAll and runtime unlock", func(t *testing.T) {
		w := physics3d.NewWorld()
		def := physics3d.NewDynamicBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
			physics3d.Vec3{X: 1, Y: 5, Z: -2},
			2.0,
		)
		def.AllowedDOFs = physics3d.LockLinearAll
		b := w.AddBody(def)
		b.ApplyImpulseAtPoint(physics3d.Vec3{X: 5}, b.Pos.Add(physics3d.Vec3{Y: 0.5}))
		for range 30 {
			w.Step(dt)
		}
		if b.Pos != (physics3d.Vec3{X: 1, Y: 5, Z: -2}) || b.Vel != (physics3d.Vec3{}) {
			t.Fatalf("LockLinearAll body moved: Pos=%+v Vel=%+v", b.Pos, b.Vel)
		}
		if b.AngVel.LenSq() == 0 {
			t.Fatal("LockLinearAll body failed to spin from off-center impulse")
		}

		// Runtime lock/unlock preserves computed inertia tensor when LockRotation is false.
		b2Def := physics3d.NewDynamicBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
			physics3d.Vec3{X: 5, Y: 5, Z: 0},
			2.0,
		)
		b2Def.AllowedDOFs = physics3d.LockAngularAll
		b2 := w.AddBody(b2Def)
		b2.ApplyTorque(physics3d.Vec3{Y: 10})
		w.Step(dt)
		if b2.AngVel != (physics3d.Vec3{}) {
			t.Fatalf("LockAngularAll allowed rotation: %+v", b2.AngVel)
		}
		b2.AllowedDOFs = physics3d.DOFsAll
		b2.ApplyTorque(physics3d.Vec3{Y: 10})
		w.Step(dt)
		if !(b2.AngVel.Y > 0) {
			t.Fatalf("unlocking AllowedDOFs did not restore rotation: %+v", b2.AngVel)
		}
	})

	t.Run("scalar inertia fallback and LockRotation combination", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.Gravity = physics3d.Vec3{}
		b := w.AddBody(physics3d.Body{
			Shape:       physics3d.SphereShape(physics3d.Sphere{Radius: 0.5}),
			Mass:        2.0,
			InvInertia:  1.5,
			AllowedDOFs: physics3d.LockAngularX | physics3d.LockAngularZ,
		})
		invT := b.WorldInvInertiaTensor()
		if invT.XX != 0 || invT.ZZ != 0 || invT.YY != 1.5 {
			t.Fatalf("scalar fallback WorldInvInertiaTensor = %+v, want diag(0, 1.5, 0)", invT)
		}
		b.ApplyAngularImpulse(physics3d.Vec3{X: 2, Y: 3, Z: 4})
		if b.AngVel.X != 0 || b.AngVel.Z != 0 || !(b.AngVel.Y > 0) {
			t.Fatalf("scalar fallback angular lock failed: AngVel=%+v", b.AngVel)
		}

		lr := physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.5}), physics3d.Vec3{X: 5}, 1.0)
		lr.LockRotation = true
		lr.AllowedDOFs = physics3d.LockLinearX
		bLR := w.AddBody(lr)
		bLR.ApplyImpulseAtPoint(physics3d.Vec3{X: 5, Y: 2}, bLR.Pos.Add(physics3d.Vec3{Z: 0.4}))
		w.Step(dt)
		if bLR.Vel.X != 0 || bLR.AngVel != (physics3d.Vec3{}) || !(bLR.Vel.Y > 0) {
			t.Fatalf("LockRotation + LockLinearX failed: Vel=%+v AngVel=%+v", bLR.Vel, bLR.AngVel)
		}
	})

	t.Run("joints and CCD honor AllowedDOFs", func(t *testing.T) {
		w := physics3d.NewWorld()
		anchor := w.AddBody(physics3d.NewStaticBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.2}), physics3d.Vec3{Y: 4}))
		bobDef := physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.4}), physics3d.Vec3{X: 2, Y: 4, Z: 0}, 1.0)
		bobDef.AllowedDOFs = physics3d.LockLinearY | physics3d.LockAngularAll
		bob := w.AddBody(bobDef)
		w.AddJoint(physics3d.NewDistanceJoint(anchor, bob, physics3d.Vec3{}, physics3d.Vec3{}, 1.5, 1.5))
		for range 30 {
			w.Step(dt)
		}
		if !(math.Abs(float64(bob.Pos.Y-4.0)) <= 1e-5) || bob.Vel.Y != 0 || bob.AngVel != (physics3d.Vec3{}) {
			t.Fatalf("joint violated AllowedDOFs: Pos=%+v Vel=%+v AngVel=%+v", bob.Pos, bob.Vel, bob.AngVel)
		}

		// Bullet CCD against dynamic target locked to XY plane.
		w2 := physics3d.NewWorld()
		w2.Gravity = physics3d.Vec3{}
		targetDef := physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}), physics3d.Vec3{X: 0, Y: 0, Z: 1.5}, 2.0)
		targetDef.AllowedDOFs = physics3d.DOFsPlaneXY
		target := w2.AddBody(targetDef)
		bulletDef := physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.2}), physics3d.Vec3{X: -3, Y: 0.3, Z: 1.5}, 1.0)
		bulletDef.Bullet = true
		bulletDef.Vel = physics3d.Vec3{X: 240, Z: 40}
		w2.AddBody(bulletDef)
		w2.Step(dt)
		if !(math.Abs(float64(target.Pos.Z-1.5)) <= 1e-5) || target.Vel.Z != 0 || target.AngVel.X != 0 || target.AngVel.Y != 0 {
			t.Fatalf("CCD violated target AllowedDOFs: Pos=%+v Vel=%+v AngVel=%+v", target.Pos, target.Vel, target.AngVel)
		}
	})
}

func TestAllowedDOFsParallelParity(t *testing.T) {
	const dt = time.Second / 60
	build := func(workers int) *physics3d.World {
		w := physics3d.NewWorld()
		w.Workers = workers
		locks := []physics3d.AllowedDOFs{
			physics3d.DOFsPlaneXY,
			physics3d.DOFsPlaneXZ,
			physics3d.LockLinearX,
			physics3d.LockAngularX | physics3d.LockAngularZ,
			physics3d.LockLinearY | physics3d.LockAngularY,
			physics3d.LockAll,
		}
		for i, lk := range locks {
			x0 := float32(i) * 12
			w.AddBody(physics3d.NewStaticBody(
				physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 3, Y: 0.5, Z: 3}}),
				physics3d.Vec3{X: x0, Y: -0.5},
			))
			b1Def := physics3d.NewDynamicBody(
				physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
				physics3d.Vec3{X: x0, Y: 0.52},
				2.0,
			)
			b1Def.AllowedDOFs = lk
			b1Def.Vel = physics3d.Vec3{X: 1.2, Y: -0.5, Z: 0.8}
			b1Def.AngVel = physics3d.Vec3{X: 0.4, Y: 0.7, Z: -0.3}
			b1 := w.AddBody(b1Def)

			b2Def := physics3d.NewDynamicBody(
				physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.45, Y: 0.45, Z: 0.45}}),
				physics3d.Vec3{X: x0 + 0.15, Y: 1.55, Z: 0.1},
				1.0,
			)
			b2Def.AllowedDOFs = lk
			b2Def.Rot = physics3d.QuatFromAxisAngle(physics3d.Vec3{X: 0.4, Y: 0.3, Z: 0.8}.Norm(), 0.2)
			b2 := w.AddBody(b2Def)
			if i%2 == 0 {
				w.AddJoint(physics3d.NewDistanceJoint(b1, b2, physics3d.Vec3{Y: 0.5}, physics3d.Vec3{Y: -0.45}, 0, 0.25))
			}
		}
		return w
	}

	w1 := build(1)
	w4 := build(4)
	for range 60 {
		w1.Step(dt)
		w4.Step(dt)
	}
	if w1.Checksum() != w4.Checksum() {
		t.Fatalf("Workers=1 (%#x) != Workers=4 (%#x) with AllowedDOFs", w1.Checksum(), w4.Checksum())
	}
}

func TestSurfaceVelConveyorAndTurntable(t *testing.T) {
	const dt = time.Second / 60

	t.Run("static body conveyor and sleeping wakeup", func(t *testing.T) {
		w := physics3d.NewWorld()
		beltDef := physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 25, Y: 0.5, Z: 5}}),
			physics3d.Vec3{Y: -0.5},
		)
		beltDef.Friction = 0.9
		belt := w.AddBody(beltDef)

		crateDef := physics3d.NewDynamicBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
			physics3d.Vec3{Y: 0.51},
			1.0,
		)
		crateDef.Friction = 0.9
		crateDef.LinearDamping = 0
		crate := w.AddBody(crateDef)

		// Let the crate settle and fall asleep on the stopped belt.
		for range 120 {
			w.Step(dt)
		}
		if !crate.Sleeping {
			t.Fatal("expected crate to sleep while conveyor is off")
		}

		// Turn the conveyor on: static body stays fixed, sleeping crate wakes and moves +X.
		belt.SurfaceVel = physics3d.Vec3{X: 3.5}
		for range 90 {
			w.Step(dt)
		}
		if belt.Pos != (physics3d.Vec3{Y: -0.5}) || belt.Vel != (physics3d.Vec3{}) || belt.AngVel != (physics3d.Vec3{}) {
			t.Fatalf("static conveyor moved: Pos=%+v Vel=%+v AngVel=%+v", belt.Pos, belt.Vel, belt.AngVel)
		}
		if crate.Sleeping {
			t.Fatal("crate stayed asleep on active conveyor")
		}
		if !(crate.Vel.X >= 3.0) || !(crate.Pos.X >= 2.0) {
			t.Fatalf("crate was not conveyed in +X: Pos=%+v Vel=%+v", crate.Pos, crate.Vel)
		}
	})

	t.Run("static body turntable SurfaceAngularVel", func(t *testing.T) {
		w := physics3d.NewWorld()
		tableDef := physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 10, Y: 0.5, Z: 10}}),
			physics3d.Vec3{Y: -0.5},
		)
		tableDef.Friction = 0.9
		tableDef.SurfaceAngularVel = physics3d.Vec3{Y: 2.0}
		table := w.AddBody(tableDef)

		boxDef := physics3d.NewDynamicBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.4, Y: 0.4, Z: 0.4}}),
			physics3d.Vec3{X: 2.0, Y: 0.41, Z: 0},
			1.0,
		)
		boxDef.Friction = 0.9
		box := w.AddBody(boxDef)

		for range 20 {
			w.Step(dt)
		}
		if table.Rot != physics3d.QuatIdentity() || table.AngVel != (physics3d.Vec3{}) {
			t.Fatalf("static turntable rotated: Rot=%+v AngVel=%+v", table.Rot, table.AngVel)
		}
		// (0, 2, 0) x (2, 0, 0) = (0, 0, -4): box moves toward -Z.
		if !(box.Vel.Z < -0.5) || !(box.Pos.Z < -0.05) {
			t.Fatalf("box not driven tangentially by turntable: Pos=%+v Vel=%+v", box.Pos, box.Vel)
		}
	})

	t.Run("static TriMeshCollider conveyor and wakeup", func(t *testing.T) {
		w := physics3d.NewWorld()
		verts := []physics3d.Vec3{
			{X: -20, Y: 0, Z: -5},
			{X: 20, Y: 0, Z: -5},
			{X: 20, Y: 0, Z: 5},
			{X: -20, Y: 0, Z: 5},
		}
		tm := physics3d.NewTriMeshCollider(verts, []uint32{0, 2, 1, 0, 3, 2})
		tm.Friction = 0.9
		w.AddTriMesh(tm)

		boxDef := physics3d.NewDynamicBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
			physics3d.Vec3{Y: 0.51},
			1.0,
		)
		boxDef.Friction = 0.9
		boxDef.LinearDamping = 0
		box := w.AddBody(boxDef)

		for range 120 {
			w.Step(dt)
		}
		if !box.Sleeping {
			t.Fatal("expected box to sleep on stationary TriMesh")
		}
		tm.SurfaceVel = physics3d.Vec3{X: 3.0}
		for range 90 {
			w.Step(dt)
		}
		if !(box.Vel.X >= 2.5) || !(box.Pos.X >= 1.5) {
			t.Fatalf("TriMesh conveyor did not move box: Pos=%+v Vel=%+v", box.Pos, box.Vel)
		}
	})

	t.Run("non-finite SurfaceVel sanitization", func(t *testing.T) {
		nan := float32(math.NaN())
		inf := float32(math.Inf(1))
		w := physics3d.NewWorld()
		floorDef := physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 10, Y: 0.5, Z: 10}}),
			physics3d.Vec3{Y: -0.5},
		)
		floorDef.SurfaceVel = physics3d.Vec3{X: nan, Y: inf}
		floorDef.SurfaceAngularVel = physics3d.Vec3{Y: -inf}
		floor := w.AddBody(floorDef)
		if floor.SurfaceVel != (physics3d.Vec3{}) || floor.SurfaceAngularVel != (physics3d.Vec3{}) {
			t.Fatalf("AddBody did not sanitize non-finite SurfaceVel: %+v %+v", floor.SurfaceVel, floor.SurfaceAngularVel)
		}

		// Direct post-AddBody mutation to NaN must also be sanitized cleanly at solve time.
		floor.SurfaceVel = physics3d.Vec3{X: nan}
		floor.SurfaceAngularVel = physics3d.Vec3{Z: inf}
		box := w.AddBody(physics3d.NewDynamicBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
			physics3d.Vec3{Y: 0.52},
			1.0,
		))
		for range 10 {
			w.Step(dt)
		}
		if math.IsNaN(float64(box.Pos.X)) || math.IsNaN(float64(box.Vel.X)) || math.IsInf(float64(box.Vel.X), 0) {
			t.Fatalf("non-finite SurfaceVel poisoned dynamic body: Pos=%+v Vel=%+v", box.Pos, box.Vel)
		}
	})

	t.Run("XPBD soft body conveyor friction", func(t *testing.T) {
		w := physics3d.NewWorld()
		beltDef := physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 20, Y: 0.5, Z: 5}}),
			physics3d.Vec3{Y: -0.5},
		)
		beltDef.Friction = 0.9
		beltDef.SurfaceVel = physics3d.Vec3{X: 4.0}
		w.AddBody(beltDef)

		sw := physics3d.NewSoftWorld()
		sw.World = w
		idx := sw.AddParticle(physics3d.Particle{
			Pos:      physics3d.Vec3{Y: 0.1},
			InvMass:  1.0,
			Radius:   0.1,
			Friction: 0.9,
		})
		for range 60 {
			sw.Step(dt)
		}
		if !(sw.Particles[idx].Pos.X >= 1.0) {
			t.Fatalf("XPBD particle was not conveyed by static SurfaceVel: Pos=%+v", sw.Particles[idx].Pos)
		}
	})

	t.Run("parallel parity across conveyor islands", func(t *testing.T) {
		build := func(workers int) *physics3d.World {
			w := physics3d.NewWorld()
			w.Workers = workers
			for i := range 4 {
				x0 := float32(i) * 15
				beltDef := physics3d.NewStaticBody(
					physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 4, Y: 0.5, Z: 4}}),
					physics3d.Vec3{X: x0, Y: -0.5},
				)
				beltDef.Friction = 0.8
				beltDef.SurfaceVel = physics3d.Vec3{X: float32(i+1) * 1.5}
				beltDef.SurfaceAngularVel = physics3d.Vec3{Y: float32(i%2) * 0.8}
				w.AddBody(beltDef)
				box := w.AddBody(physics3d.NewDynamicBody(
					physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
					physics3d.Vec3{X: x0, Y: 0.52},
					1.5,
				))
				box.Friction = 0.8
			}
			return w
		}
		w1, w4 := build(1), build(4)
		for range 45 {
			w1.Step(dt)
			w4.Step(dt)
		}
		if w1.Checksum() != w4.Checksum() {
			t.Fatalf("conveyor Workers=1 (%#x) != Workers=4 (%#x)", w1.Checksum(), w4.Checksum())
		}
	})
}

func TestApplyForceTorqueSubstepSafe(t *testing.T) {
	const dt = time.Second / 60

	t.Run("substep-safe hover balances gravity with zero bounce", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.Substeps = 4
		bDef := physics3d.NewDynamicBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
			physics3d.Vec3{Y: 5.0},
			2.5,
		)
		bDef.LinearDamping = 0
		bDef.AngularDamping = 0
		b := w.AddBody(bDef)

		hoverForce := w.Gravity.Neg().Scale(b.Mass)
		for range 60 {
			b.ApplyForce(hoverForce)
			if b.Force() != hoverForce {
				t.Fatalf("Force() = %+v, want %+v", b.Force(), hoverForce)
			}
			w.Step(dt)
			if b.Force() != (physics3d.Vec3{}) || b.Torque() != (physics3d.Vec3{}) {
				t.Fatalf("forces not auto-cleared after Step: F=%+v T=%+v", b.Force(), b.Torque())
			}
		}
		if !(math.Abs(float64(b.Pos.Y-5.0)) <= 1e-4) || !(math.Abs(float64(b.Vel.Y)) <= 1e-4) {
			t.Fatalf("substep-balanced hover drifted: Pos=%+v Vel=%+v", b.Pos, b.Vel)
		}
		if b.Sleeping {
			t.Fatal("actively hovered body should not fall asleep while force is applied")
		}
	})

	t.Run("ApplyForceAtPoint, ApplyTorque, ClearForces, sleep wake, and sanitization", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.Gravity = physics3d.Vec3{}
		bDef := physics3d.NewDynamicBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
			physics3d.Vec3{},
			2.0,
		)
		bDef.LinearDamping = 0
		bDef.AngularDamping = 0
		b := w.AddBody(bDef)
		b.Sleeping = true

		// Non-finite inputs must be ignored without waking.
		nan := float32(math.NaN())
		b.ApplyForce(physics3d.Vec3{X: nan})
		b.ApplyTorque(physics3d.Vec3{Y: float32(math.Inf(1))})
		b.ApplyForceAtPoint(physics3d.Vec3{X: 1}, physics3d.Vec3{Y: nan})
		if !b.Sleeping || b.Force() != (physics3d.Vec3{}) || b.Torque() != (physics3d.Vec3{}) {
			t.Fatalf("non-finite force/torque affected body: sleeping=%v F=%+v T=%+v", b.Sleeping, b.Force(), b.Torque())
		}

		// ClearForces clears pending accumulators.
		b.ApplyForce(physics3d.Vec3{X: 10})
		b.ApplyTorque(physics3d.Vec3{Y: 5})
		b.ClearForces()
		if b.Force() != (physics3d.Vec3{}) || b.Torque() != (physics3d.Vec3{}) {
			t.Fatalf("ClearForces failed: F=%+v T=%+v", b.Force(), b.Torque())
		}

		// Re-sleep and wake via ApplyForceAtPoint.
		b.Sleeping = true
		b.ApplyForceAtPoint(physics3d.Vec3{X: 6}, physics3d.Vec3{Y: 0.5})
		if b.Sleeping {
			t.Fatal("ApplyForceAtPoint did not wake sleeping body")
		}
		for range 10 {
			b.ApplyForceAtPoint(physics3d.Vec3{X: 6}, b.Pos.Add(physics3d.Vec3{Y: 0.5}))
			w.Step(dt)
		}
		if !(b.Vel.X > 0.4) || !(b.AngVel.Z < -0.5) {
			t.Fatalf("ApplyForceAtPoint did not accelerate linearly and angularly: Vel=%+v AngVel=%+v", b.Vel, b.AngVel)
		}

		// Static and kinematic bodies ignore ApplyForce/ApplyTorque.
		st := w.AddBody(physics3d.NewStaticBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.5}), physics3d.Vec3{X: 10}))
		kinDef := physics3d.NewStaticBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.5}), physics3d.Vec3{X: 20})
		kinDef.Static = false
		kinDef.Kinematic = true
		kin := w.AddBody(kinDef)
		st.ApplyForce(physics3d.Vec3{X: 10})
		st.ApplyTorque(physics3d.Vec3{Y: 10})
		kin.ApplyForce(physics3d.Vec3{X: 10})
		kin.ApplyTorque(physics3d.Vec3{Y: 10})
		if st.Force() != (physics3d.Vec3{}) || kin.Force() != (physics3d.Vec3{}) {
			t.Fatal("static/kinematic body accepted force")
		}

		// AllowedDOFs filters ApplyForce and ApplyTorque.
		lockedDef := physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.5}), physics3d.Vec3{X: 30}, 1.0)
		lockedDef.AllowedDOFs = physics3d.LockLinearZ | physics3d.LockAngularX
		locked := w.AddBody(lockedDef)
		locked.ApplyForce(physics3d.Vec3{X: 4, Z: 9})
		locked.ApplyTorque(physics3d.Vec3{X: 8, Y: 3})
		if locked.Force().Z != 0 || locked.Force().X != 4 || locked.Torque().X != 0 || locked.Torque().Y != 3 {
			t.Fatalf("AllowedDOFs did not mask ApplyForce/ApplyTorque: F=%+v T=%+v", locked.Force(), locked.Torque())
		}
	})
}

func TestShouldCollideDeterministicContactsTriggersCCD(t *testing.T) {
	const dt = time.Second / 60

	t.Run("suppresses solid contact, trigger, CCD, and sleep wake; canonical ID order", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.Gravity = physics3d.Vec3{}

		// Deliberately insert higher ID before lower ID to verify canonical (a.ID < b.ID) order.
		wallDef := physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.1, Y: 2, Z: 2}}), physics3d.Vec3{X: 0})
		wallDef.ID = 20
		wall := w.AddBody(wallDef)

		trigDef := physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1, Y: 1, Z: 1}}), physics3d.Vec3{X: 3})
		trigDef.ID = 15
		trigDef.IsTrigger = true
		trig := w.AddBody(trigDef)

		bulletDef := physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.2}), physics3d.Vec3{X: -2}, 1.0)
		bulletDef.ID = 5
		bulletDef.Bullet = true
		bulletDef.Vel = physics3d.Vec3{X: 240}
		bullet := w.AddBody(bulletDef)

		sleeperDef := physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.4, Y: 0.4, Z: 0.4}}), physics3d.Vec3{X: 1}, 1.0)
		sleeperDef.ID = 10
		sleeperDef.Sleeping = true
		sleeper := w.AddBody(sleeperDef)

		contactCount, triggerCount := 0, 0
		w.OnContact = func(physics3d.ContactEvent) { contactCount++ }
		w.OnTrigger = func(physics3d.ContactEvent) { triggerCount++ }
		seenBadOrder := false
		w.ShouldCollide = func(a, b *physics3d.Body) bool {
			if a.ID >= b.ID {
				seenBadOrder = true
			}
			// Suppress everything involving the bullet.
			if a == bullet || b == bullet {
				return false
			}
			return true
		}

		for range 4 {
			w.Step(dt)
		}
		if seenBadOrder {
			t.Fatal("ShouldCollide received non-canonical pair order (a.ID >= b.ID)")
		}
		if !(bullet.Pos.X >= 5) {
			t.Fatalf("bullet was stopped despite ShouldCollide returning false: Pos.X=%v (wall=%d trig=%d)", bullet.Pos.X, wall.ID, trig.ID)
		}
		if contactCount != 0 || triggerCount != 0 {
			t.Fatalf("expected 0 contact/trigger events, got contacts=%d triggers=%d", contactCount, triggerCount)
		}
		if !sleeper.Sleeping {
			t.Fatal("rejected ShouldCollide pair woke sleeping body")
		}
	})

	t.Run("Workers=1 vs Workers=4 deterministic order and parity", func(t *testing.T) {
		run := func(workers int) (uint64, []string) {
			w := physics3d.NewWorld()
			w.Workers = workers
			var calls []string
			w.ShouldCollide = func(a, b *physics3d.Body) bool {
				calls = append(calls, fmt.Sprintf("%d:%d", a.ID, b.ID))
				return (a.ID+b.ID)%3 != 0
			}
			for i := range 4 {
				x0 := float32(i) * 10
				w.AddBody(physics3d.NewStaticBody(
					physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 3, Y: 0.5, Z: 3}}),
					physics3d.Vec3{X: x0, Y: -0.5},
				))
				w.AddBody(physics3d.NewDynamicBody(
					physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
					physics3d.Vec3{X: x0, Y: 0.45},
					1.0,
				))
			}
			for range 15 {
				w.Step(dt)
			}
			return w.Checksum(), calls
		}
		cs1, log1 := run(1)
		cs4, log4 := run(4)
		if cs1 != cs4 {
			t.Fatalf("ShouldCollide checksum Workers=1 (%#x) != Workers=4 (%#x)", cs1, cs4)
		}
		if !slices.Equal(log1, log4) || len(log1) == 0 {
			t.Fatalf("ShouldCollide call order diverged: len1=%d len4=%d", len(log1), len(log4))
		}
	})
}

func TestPreSolveDisableAndOverrides(t *testing.T) {
	const dt = time.Second / 60

	t.Run("one-way platform via PreSolve Disable (including CCD)", func(t *testing.T) {
		w := physics3d.NewWorld()
		plat := w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 5, Y: 0.1, Z: 5}}),
			physics3d.Vec3{Y: 2.0},
		))
		ballDef := physics3d.NewDynamicBody(
			physics3d.SphereShape(physics3d.Sphere{Radius: 0.25}),
			physics3d.Vec3{Y: 0.5},
			1.0,
		)
		ballDef.Bullet = true
		ballDef.Vel = physics3d.Vec3{Y: 12.0}
		ballDef.LinearDamping = 0
		ball := w.AddBody(ballDef)

		w.PreSolve = func(c *physics3d.PreSolveContact) {
			if c.BodyA != plat && c.BodyB != plat {
				return
			}
			other := c.BodyA
			if other == plat {
				other = c.BodyB
			}
			if other != nil && other.Vel.Y > 0 {
				c.Disable()
			}
		}

		peakY := ball.Pos.Y
		for range 180 {
			w.Step(dt)
			peakY = max(peakY, ball.Pos.Y)
		}
		if !(peakY >= 4.0) {
			t.Fatalf("ball did not pass upward through one-way platform: peakY=%v", peakY)
		}
		if !(ball.Pos.Y >= 2.1) || !(ball.Pos.Y <= 2.6) {
			t.Fatalf("ball did not land on top of one-way platform: final Pos.Y=%v", ball.Pos.Y)
		}
	})

	t.Run("Friction, Restitution, TangentVel overrides and sanitization", func(t *testing.T) {
		// Restitution override: bouncy landing on 0-restitution floor.
		wBounce := physics3d.NewWorld()
		wBounce.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 10, Y: 0.5, Z: 10}}),
			physics3d.Vec3{Y: -0.5},
		))
		bDef := physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.4}), physics3d.Vec3{Y: 3.0}, 1.0)
		bDef.LinearDamping = 0
		bDef.Restitution = 0
		ball := wBounce.AddBody(bDef)
		wBounce.PreSolve = func(c *physics3d.PreSolveContact) {
			c.Restitution = 0.95
		}
		hitBottom := false
		maxAfter := float32(0)
		for range 90 {
			wBounce.Step(dt)
			if ball.Pos.Y < 0.6 {
				hitBottom = true
			}
			if hitBottom && (math.IsNaN(float64(ball.Pos.Y)) || ball.Pos.Y > maxAfter) {
				maxAfter = ball.Pos.Y
			}
		}
		if !(maxAfter >= 2.0) {
			t.Fatalf("PreSolve Restitution override did not bounce: maxAfter=%v", maxAfter)
		}

		// Friction override (0) and TangentVel override on TriMesh + sanitization of NaN/negative.
		wSlide := physics3d.NewWorld()
		verts := []physics3d.Vec3{
			{X: -20, Y: 0, Z: -5},
			{X: 20, Y: 0, Z: -5},
			{X: 20, Y: 0, Z: 5},
			{X: -20, Y: 0, Z: 5},
		}
		tm := physics3d.NewTriMeshCollider(verts, []uint32{0, 2, 1, 0, 3, 2})
		tm.Friction = 0.9
		wSlide.AddTriMesh(tm)
		crateDef := physics3d.NewDynamicBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
			physics3d.Vec3{Y: 0.51},
			1.0,
		)
		crateDef.Friction = 0.9
		crateDef.LinearDamping = 0
		crate := wSlide.AddBody(crateDef)
		wSlide.PreSolve = func(c *physics3d.PreSolveContact) {
			if c.TriMesh == tm {
				c.Friction = 0.8
				c.TangentVel = physics3d.Vec3{X: 4.0}
			}
		}
		for range 60 {
			wSlide.Step(dt)
		}
		if !(crate.Vel.X >= 3.0) || !(crate.Pos.X >= 1.5) {
			t.Fatalf("PreSolve TangentVel on TriMesh did not convey crate: Pos=%+v Vel=%+v", crate.Pos, crate.Vel)
		}

		// Non-finite & out-of-range overrides are sanitized.
		nan := float32(math.NaN())
		inf := float32(math.Inf(1))
		wSlide.PreSolve = func(c *physics3d.PreSolveContact) {
			c.Friction = nan
			c.Restitution = inf
			c.TangentVel = physics3d.Vec3{X: nan, Y: -inf}
		}
		for range 5 {
			wSlide.Step(dt)
		}
		if math.IsNaN(float64(crate.Pos.X)) || math.IsNaN(float64(crate.Vel.X)) {
			t.Fatalf("PreSolve non-finite overrides poisoned body: Pos=%+v Vel=%+v", crate.Pos, crate.Vel)
		}
	})

	t.Run("Workers=1 vs Workers=4 deterministic PreSolve order and parity", func(t *testing.T) {
		run := func(workers int) (uint64, []string) {
			w := physics3d.NewWorld()
			w.Workers = workers
			var calls []string
			w.PreSolve = func(c *physics3d.PreSolveContact) {
				bID := 0
				if c.BodyB != nil {
					bID = c.BodyB.ID
				}
				calls = append(calls, fmt.Sprintf("%d:%d", c.BodyA.ID, bID))
				c.Friction = 0.4
				c.TangentVel = physics3d.Vec3{X: 1.5}
			}
			for i := range 4 {
				x0 := float32(i) * 12
				w.AddBody(physics3d.NewStaticBody(
					physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 4, Y: 0.5, Z: 4}}),
					physics3d.Vec3{X: x0, Y: -0.5},
				))
				w.AddBody(physics3d.NewDynamicBody(
					physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
					physics3d.Vec3{X: x0, Y: 0.51},
					1.0,
				))
			}
			for range 20 {
				w.Step(dt)
			}
			return w.Checksum(), calls
		}
		cs1, log1 := run(1)
		cs4, log4 := run(4)
		if cs1 != cs4 {
			t.Fatalf("PreSolve checksum Workers=1 (%#x) != Workers=4 (%#x)", cs1, cs4)
		}
		if !slices.Equal(log1, log4) || len(log1) == 0 {
			t.Fatalf("PreSolve call order diverged: len1=%d len4=%d", len(log1), len(log4))
		}
	})
}

func TestSnapshotV8RoundTripAndValidation(t *testing.T) {
	const dt = time.Second / 60

	w := physics3d.NewWorld()
	beltDef := physics3d.NewStaticBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 10, Y: 0.5, Z: 10}}),
		physics3d.Vec3{Y: -0.5},
	)
	beltDef.SurfaceVel = physics3d.Vec3{X: 2.5}
	beltDef.SurfaceAngularVel = physics3d.Vec3{Y: 0.4}
	w.AddBody(beltDef)

	verts := []physics3d.Vec3{
		{X: 15, Y: 0, Z: -3},
		{X: 25, Y: 0, Z: -3},
		{X: 25, Y: 0, Z: 3},
		{X: 15, Y: 0, Z: 3},
	}
	tm := physics3d.NewTriMeshCollider(verts, []uint32{0, 2, 1, 0, 3, 2})
	tm.SurfaceVel = physics3d.Vec3{Z: -3.0}
	tm.SurfaceAngularVel = physics3d.Vec3{Y: 0.2}
	w.AddTriMesh(tm)

	boxDef := physics3d.NewDynamicBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
		physics3d.Vec3{Y: 0.52},
		2.0,
	)
	boxDef.AllowedDOFs = physics3d.DOFsPlaneXY
	box := w.AddBody(boxDef)

	// Attach callbacks (must survive in-place Restore and not affect Checksum).
	hookCalled := false
	w.ShouldCollide = func(a, b *physics3d.Body) bool { return true }
	w.PreSolve = func(c *physics3d.PreSolveContact) { hookCalled = true }

	// Apply pending forces before Save to verify mid-frame force/torque persistence.
	box.ApplyForce(physics3d.Vec3{X: 7.0, Y: 3.0})
	box.ApplyTorque(physics3d.Vec3{Z: 1.5})

	snap := w.Save()
	if snap.Version != physics3d.SnapshotVersion {
		t.Fatalf("SnapshotVersion = %d, want %d", snap.Version, physics3d.SnapshotVersion)
	}
	snapCS := w.Checksum()
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	var decoded physics3d.WorldSnapshot
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}

	// Step original world.
	for range 30 {
		w.Step(dt)
	}
	wantCS := w.Checksum()

	// Restore in place and re-step: callbacks stay attached and result is bit-identical.
	hookCalled = false
	if err := w.Restore(decoded); err != nil {
		t.Fatalf("in-place Restore: %v", err)
	}
	if w.Checksum() != snapCS {
		t.Fatalf("restored Checksum = %#x, want %#x", w.Checksum(), snapCS)
	}
	if box.Force() != (physics3d.Vec3{X: 7.0, Y: 3.0}) || box.Torque() != (physics3d.Vec3{Z: 1.5}) {
		t.Fatalf("pending forces not restored: F=%+v T=%+v", box.Force(), box.Torque())
	}
	for range 30 {
		w.Step(dt)
	}
	if !hookCalled {
		t.Fatal("in-place Restore cleared PreSolve callback")
	}
	if w.Checksum() != wantCS {
		t.Fatalf("re-stepped Checksum = %#x, want %#x", w.Checksum(), wantCS)
	}

	// Restore into a fresh world without callbacks: Checksum matches identically.
	fresh := physics3d.NewWorld()
	if err := fresh.Restore(decoded); err != nil {
		t.Fatalf("fresh Restore: %v", err)
	}
	if fresh.Checksum() != snapCS {
		t.Fatalf("fresh Checksum = %#x, want %#x", fresh.Checksum(), snapCS)
	}
	for range 30 {
		fresh.Step(dt)
	}
	if fresh.Checksum() != wantCS {
		t.Fatalf("fresh re-stepped Checksum = %#x, want %#x", fresh.Checksum(), wantCS)
	}

	// Backward compatibility: v7 snapshot restores cleanly with zero v8 fields.
	v7 := physics3d.WorldSnapshot{
		Version: 7,
		Bodies: []physics3d.BodySnapshot{
			{ID: 1, Pos: physics3d.Vec3{Y: 1}, Mass: 1, InvMass: 1, Shape: physics3d.SphereShape(physics3d.Sphere{Radius: 0.5})},
		},
	}
	if err := fresh.Restore(v7); err != nil {
		t.Fatalf("v7 Restore failed: %v", err)
	}
	if fresh.Bodies()[0].AllowedDOFs != physics3d.DOFsAll || fresh.Bodies()[0].SurfaceVel != (physics3d.Vec3{}) {
		t.Fatalf("v7 Restore unexpected defaults: %+v", fresh.Bodies()[0])
	}

	// Validation rejects invalid AllowedDOFs bits and non-finite v8 vectors.
	nan := float32(math.NaN())
	for _, tc := range []struct {
		name string
		snap physics3d.WorldSnapshot
	}{
		{"invalid allowedDOFs", physics3d.WorldSnapshot{Version: 8, Bodies: []physics3d.BodySnapshot{{ID: 1, AllowedDOFs: physics3d.AllowedDOFs(0x80)}}}},
		{"NaN body SurfaceVel", physics3d.WorldSnapshot{Version: 8, Bodies: []physics3d.BodySnapshot{{ID: 1, SurfaceVel: physics3d.Vec3{X: nan}}}}},
		{"NaN body SurfaceAngularVel", physics3d.WorldSnapshot{Version: 8, Bodies: []physics3d.BodySnapshot{{ID: 1, SurfaceAngularVel: physics3d.Vec3{Y: nan}}}}},
		{"NaN body Force", physics3d.WorldSnapshot{Version: 8, Bodies: []physics3d.BodySnapshot{{ID: 1, Force: physics3d.Vec3{Z: nan}}}}},
		{"NaN body Torque", physics3d.WorldSnapshot{Version: 8, Bodies: []physics3d.BodySnapshot{{ID: 1, Torque: physics3d.Vec3{X: nan}}}}},
		{"NaN triMesh SurfaceVel", physics3d.WorldSnapshot{Version: 8, TriMeshes: []physics3d.TriMeshSnapshot{{ID: 1, SurfaceVel: physics3d.Vec3{X: nan}}}}},
		{"NaN triMesh SurfaceAngularVel", physics3d.WorldSnapshot{Version: 8, TriMeshes: []physics3d.TriMeshSnapshot{{ID: 1, SurfaceAngularVel: physics3d.Vec3{Z: nan}}}}},
	} {
		if err := fresh.Restore(tc.snap); err == nil {
			t.Fatalf("Restore(%s) succeeded, want error", tc.name)
		}
	}
}

func TestAllowedDOFsPartialLocksAllSevenJointTypes(t *testing.T) {
	const dt = time.Second / 60

	t.Run("BallJoint with partial linear+angular lock", func(t *testing.T) {
		w := physics3d.NewWorld()
		anchor := w.AddBody(physics3d.NewStaticBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.2}), physics3d.Vec3{Y: 5}))
		bobDef := physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.3}), physics3d.Vec3{X: 2, Y: 5}, 1.0)
		bobDef.AllowedDOFs = physics3d.LockLinearZ | physics3d.LockAngularX | physics3d.LockAngularY
		bob := w.AddBody(bobDef)
		w.AddJoint(physics3d.NewBallJoint(anchor, bob, physics3d.Vec3{}, physics3d.Vec3{X: -2}))
		for range 45 {
			w.Step(dt)
		}
		if !(math.Abs(float64(bob.Pos.Z)) <= 1e-4) {
			t.Fatalf("BallJoint bob drifted in locked Z: %v", bob.Pos.Z)
		}
		dist := bob.Pos.Sub(anchor.Pos).Len()
		if !(math.Abs(float64(dist-2.0)) <= 0.12) {
			t.Fatalf("BallJoint did not hold anchor distance on partial lock: dist=%v pos=%+v", dist, bob.Pos)
		}
		if !(bob.Pos.Y <= 4.6) {
			t.Fatalf("BallJoint bob failed to swing under gravity: pos=%+v", bob.Pos)
		}
	})

	t.Run("FixedJoint with partial angular lock", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.Gravity = physics3d.Vec3{}
		base := w.AddBody(physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}), physics3d.Vec3{}))
		armDef := physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}), physics3d.Vec3{X: 1.5}, 1.0)
		armDef.AllowedDOFs = physics3d.LockAngularX
		arm := w.AddBody(armDef)
		w.AddJoint(physics3d.NewFixedJoint(base, arm, physics3d.Vec3{X: 0.75}, physics3d.Vec3{X: -0.75}))
		arm.ApplyTorque(physics3d.Vec3{Y: 20, Z: 20})
		for range 30 {
			w.Step(dt)
		}
		// Orientation must stay tightly aligned on unlocked Y/Z axes (rank-deficient SymMat3.Solve).
		fwd := arm.Rot.RotateVec(physics3d.Vec3{X: 1})
		if !(fwd.X >= 0.98) || !(math.Abs(float64(arm.Pos.X-1.5)) <= 0.08) {
			t.Fatalf("FixedJoint broke under partial angular lock: fwd=%+v pos=%+v angVel=%+v", fwd, arm.Pos, arm.AngVel)
		}
	})

	t.Run("HingeJoint with single-axis perpendicular angular lock", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.Gravity = physics3d.Vec3{}
		frame := w.AddBody(physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.2, Y: 0.5, Z: 0.2}}), physics3d.Vec3{}))
		doorDef := physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1.0, Y: 0.5, Z: 0.1}}), physics3d.Vec3{X: 1.0}, 1.0)
		// Hinge axis is Z; locking X makes the 2x2 perpendicular (X,Y) block singular while Y must remain locked by the hinge.
		doorDef.AllowedDOFs = physics3d.LockAngularX
		doorDef.AngVel = physics3d.Vec3{Y: 6.0, Z: 2.0}
		door := w.AddBody(doorDef)
		w.AddJoint(physics3d.NewHingeJoint(frame, door, physics3d.Vec3{}, physics3d.Vec3{X: -1.0}, physics3d.Vec3{Z: 1}))
		for range 20 {
			w.Step(dt)
		}
		if !(math.Abs(float64(door.AngVel.Y)) <= 0.25) {
			t.Fatalf("HingeJoint failed to kill perpendicular AngVel.Y when X was locked: AngVel=%+v", door.AngVel)
		}
		if !(math.Abs(float64(door.AngVel.Z)) >= 0.5) {
			t.Fatalf("HingeJoint stopped unlocked Z hinge spin: AngVel=%+v", door.AngVel)
		}
	})

	t.Run("SliderJoint with partial angular and linear lock", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.Gravity = physics3d.Vec3{X: 6.0, Y: -9.81, Z: 4.0}
		rail := w.AddBody(physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}), physics3d.Vec3{}))
		carDef := physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.4, Y: 0.4, Z: 0.4}}), physics3d.Vec3{}, 1.0)
		carDef.AllowedDOFs = physics3d.LockLinearZ | physics3d.LockAngularX
		car := w.AddBody(carDef)
		w.AddJoint(physics3d.NewSliderJoint(rail, car, physics3d.Vec3{}, physics3d.Vec3{}, physics3d.Vec3{X: 1}))
		for range 30 {
			w.Step(dt)
		}
		if !(car.Pos.X >= 0.4) || !(math.Abs(float64(car.Pos.Y)) <= 0.08) || !(math.Abs(float64(car.Pos.Z)) <= 1e-4) {
			t.Fatalf("SliderJoint misbehaved under partial locks: pos=%+v", car.Pos)
		}
	})

	t.Run("SixDOFJoint with partial angular and linear lock", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.Gravity = physics3d.Vec3{Y: -9.81}
		base := w.AddBody(physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}), physics3d.Vec3{}))
		partDef := physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.4, Y: 0.4, Z: 0.4}}), physics3d.Vec3{X: 1.0}, 1.0)
		partDef.AllowedDOFs = physics3d.LockLinearZ | physics3d.LockAngularX
		part := w.AddBody(partDef)
		j := physics3d.NewSixDOFJoint(base, part, physics3d.Vec3{X: 1.0}, physics3d.Vec3{})
		for i := range 3 {
			j.Linear[i].Mode = physics3d.AxisLocked
			j.Angular[i].Mode = physics3d.AxisLocked
		}
		w.AddJoint(j)
		part.ApplyTorque(physics3d.Vec3{Y: 15, Z: 15})
		for range 30 {
			w.Step(dt)
		}
		if !(math.Abs(float64(part.Pos.Y)) <= 0.1) || !(math.Abs(float64(part.Pos.Z)) <= 1e-4) {
			t.Fatalf("SixDOFJoint drifted under partial locks: pos=%+v", part.Pos)
		}
	})

	t.Run("SwingTwistJoint with partial angular lock", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.Gravity = physics3d.Vec3{Y: -9.81}
		anchor := w.AddBody(physics3d.NewStaticBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.2}), physics3d.Vec3{Y: 4}))
		limbDef := physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.2, Y: 0.6, Z: 0.2}}), physics3d.Vec3{X: 1.0, Y: 4}, 1.0)
		limbDef.AllowedDOFs = physics3d.LockLinearZ | physics3d.LockAngularX
		limb := w.AddBody(limbDef)
		j := physics3d.NewSwingTwistJoint(anchor, limb, physics3d.Vec3{}, physics3d.Vec3{X: -1.0}, physics3d.Vec3{X: 1})
		j.EnableSwingLimits = true
		j.SwingMin1, j.SwingMax1 = -0.2, 0.2
		j.SwingMin2, j.SwingMax2 = -0.2, 0.2
		j.MotorTargetVel = physics3d.Vec3{Y: 2.0}
		j.MotorMaxTorque = 20
		w.AddJoint(j)
		for range 30 {
			w.Step(dt)
		}
		dist := limb.Pos.Sub(anchor.Pos).Len()
		if !(math.Abs(float64(dist-1.0)) <= 0.12) || !(math.Abs(float64(limb.Pos.Z)) <= 1e-4) {
			t.Fatalf("SwingTwistJoint anchor broke under partial lock: dist=%v pos=%+v", dist, limb.Pos)
		}
	})

	t.Run("PathJoint with partial linear and angular lock", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.Gravity = physics3d.Vec3{X: 5.0, Y: -9.81}
		track := w.AddBody(physics3d.NewStaticBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.1}), physics3d.Vec3{}))
		cartDef := physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.3, Y: 0.3, Z: 0.3}}), physics3d.Vec3{X: 1, Y: 0}, 1.0)
		cartDef.AllowedDOFs = physics3d.LockLinearZ | physics3d.LockAngularX
		cart := w.AddBody(cartDef)
		pj, err := physics3d.NewPathJoint(track, cart, physics3d.Vec3{}, []physics3d.Vec3{{X: 0}, {X: 5}}, false)
		if err != nil {
			t.Fatalf("NewPathJoint: %v", err)
		}
		w.AddJoint(pj)
		for range 30 {
			w.Step(dt)
		}
		if !(cart.Pos.X >= 1.3) || !(math.Abs(float64(cart.Pos.Y)) <= 0.1) || !(math.Abs(float64(cart.Pos.Z)) <= 1e-4) {
			t.Fatalf("PathJoint failed under partial locks: pos=%+v", cart.Pos)
		}
	})
}

func TestShouldCollideSleepWakeAndAreaFilter(t *testing.T) {
	const dt = time.Second / 60

	t.Run("flipping ShouldCollide false wakes sleeping resting body on step 1", func(t *testing.T) {
		w := physics3d.NewWorld()
		floor := w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 5, Y: 0.5, Z: 5}}),
			physics3d.Vec3{Y: -0.5},
		))
		box := w.AddBody(physics3d.NewDynamicBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
			physics3d.Vec3{Y: 0.5},
			1.0,
		))
		allow := true
		w.ShouldCollide = func(a, b *physics3d.Body) bool {
			if (a == floor && b == box) || (a == box && b == floor) {
				return allow
			}
			return true
		}
		for range 90 {
			w.Step(dt)
		}
		if !box.Sleeping {
			t.Fatalf("expected box to fall asleep on floor, Vel=%+v", box.Vel)
		}
		restY := box.Pos.Y

		allow = false
		w.Step(dt)
		if box.Sleeping {
			t.Fatal("box stayed asleep on step 1 after ShouldCollide flipped false")
		}
		if !(box.Pos.Y < restY) {
			t.Fatalf("box did not begin falling on step 1: restY=%v nowY=%v", restY, box.Pos.Y)
		}
	})

	t.Run("ShouldCollide filters active Area trigger gravity and wakes sleepers on flip", func(t *testing.T) {
		w := physics3d.NewWorld()
		areaDef := physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 5, Y: 5, Z: 5}}),
			physics3d.Vec3{Y: 2},
		)
		areaDef.IsTrigger = true
		areaDef.Area = physics3d.AreaSettings{
			GravityMode: physics3d.AreaOverrideReplace,
			Gravity:     physics3d.Vec3{Y: 20},
		}
		area := w.AddBody(areaDef)
		ball := w.AddBody(physics3d.NewDynamicBody(
			physics3d.SphereShape(physics3d.Sphere{Radius: 0.4}),
			physics3d.Vec3{Y: 2},
			1.0,
		))

		w.ShouldCollide = func(a, b *physics3d.Body) bool {
			return !((a == area && b == ball) || (a == ball && b == area))
		}
		for range 20 {
			w.Step(dt)
		}
		if !(ball.Pos.Y < 2.0) || !(ball.Vel.Y < 0) {
			t.Fatalf("filtered Area trigger still pushed ball upward: Pos=%+v Vel=%+v", ball.Pos, ball.Vel)
		}
	})
}

func TestRuntimeAllowedDOFsAndLockRotationUnlockWakesAllSleepingStable(t *testing.T) {
	const dt = time.Second / 60

	t.Run("unlocking AllowedDOFs wakes allSleepingStable midair body", func(t *testing.T) {
		w := physics3d.NewWorld()
		boxDef := physics3d.NewDynamicBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
			physics3d.Vec3{Y: 5},
			1.0,
		)
		boxDef.AllowedDOFs = physics3d.LockLinearAll
		box := w.AddBody(boxDef)
		for range 90 {
			w.Step(dt)
		}
		if !box.Sleeping {
			t.Fatal("expected LockLinearAll midair box to fall asleep")
		}
		// Step a few extra frames so allSleepingStable fast path is definitely engaged.
		for range 5 {
			w.Step(dt)
		}

		box.AllowedDOFs = physics3d.DOFsAll
		w.Step(dt)
		if box.Sleeping {
			t.Fatal("box stayed asleep after AllowedDOFs was unlocked")
		}
		if !(box.Pos.Y < 5.0) {
			t.Fatalf("box did not fall after unlocking AllowedDOFs: Pos=%+v", box.Pos)
		}
	})

	t.Run("unlocking LockRotation wakes allSleepingStable body", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 5, Y: 0.5, Z: 5}}),
			physics3d.Vec3{Y: -0.5},
		))
		boxDef := physics3d.NewDynamicBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
			physics3d.Vec3{Y: 0.5},
			1.0,
		)
		boxDef.LockRotation = true
		box := w.AddBody(boxDef)
		for range 90 {
			w.Step(dt)
		}
		if !box.Sleeping {
			t.Fatal("expected LockRotation resting box to sleep")
		}
		for range 5 {
			w.Step(dt)
		}

		box.LockRotation = false
		w.Step(dt)
		if box.Sleeping {
			t.Fatal("box stayed asleep after LockRotation was cleared")
		}
	})
}

func TestPreSolveWarmStartFrictionZeroCCDBehindDisabledAndSurfaceVelSymmetry(t *testing.T) {
	const dt = time.Second / 60

	t.Run("PreSolve zeroing Friction clears warm-started tangentImpulse", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 20, Y: 0.5, Z: 20}}),
			physics3d.Vec3{Y: -0.5},
		))
		boxDef := physics3d.NewDynamicBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
			physics3d.Vec3{Y: 0.5},
			1.0,
		)
		boxDef.Friction = 1.0
		boxDef.LinearDamping = 0
		boxDef.Vel = physics3d.Vec3{X: 6.0}
		box := w.AddBody(boxDef)

		// Step a couple frames with high friction to populate warm-start tangentImpulse.
		for range 3 {
			w.Step(dt)
		}
		// Now halt horizontal speed and zero friction via PreSolve; stale tangentImpulse must not accelerate the box backward.
		box.Vel.X = 0
		box.AngVel = physics3d.Vec3{}
		w.PreSolve = func(c *physics3d.PreSolveContact) {
			c.Friction = 0
		}
		w.Step(dt)
		if !(math.Abs(float64(box.Vel.X)) <= 1e-4) {
			t.Fatalf("stale warm-start tangentImpulse accelerated zero-friction body: Vel=%+v", box.Vel)
		}
	})

	t.Run("CCD PreSolve Disable continues sweep to hit solid wall behind shield", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.Gravity = physics3d.Vec3{}
		shield := w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.05, Y: 2, Z: 2}}),
			physics3d.Vec3{X: 0},
		))
		wall := w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.1, Y: 2, Z: 2}}),
			physics3d.Vec3{X: 1.5},
		))
		bulletDef := physics3d.NewDynamicBody(
			physics3d.SphereShape(physics3d.Sphere{Radius: 0.15}),
			physics3d.Vec3{X: -1.5},
			1.0,
		)
		bulletDef.Bullet = true
		bulletDef.Vel = physics3d.Vec3{X: 300}
		bulletDef.LinearDamping = 0
		bullet := w.AddBody(bulletDef)

		hitShield := false
		hitWall := false
		w.PreSolve = func(c *physics3d.PreSolveContact) {
			if c.BodyA == shield || c.BodyB == shield {
				hitShield = true
				c.Disable()
			}
			if c.BodyA == wall || c.BodyB == wall {
				hitWall = true
			}
		}
		w.Step(dt)
		if !hitShield || !hitWall {
			t.Fatalf("expected CCD PreSolve on both shield and wall: hitShield=%v hitWall=%v pos=%+v", hitShield, hitWall, bullet.Pos)
		}
		if !(bullet.Pos.X > 0) || !(bullet.Pos.X < 1.5) {
			t.Fatalf("bullet did not pass shield and stop at wall behind it: Pos.X=%v", bullet.Pos.X)
		}
	})

	t.Run("SurfaceVel symmetry when conveyor is BodyA vs BodyB", func(t *testing.T) {
		run := func(conveyorFirst bool) (float32, float32) {
			w := physics3d.NewWorld()
			beltDef := physics3d.NewStaticBody(
				physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 20, Y: 0.5, Z: 5}}),
				physics3d.Vec3{Y: -0.5},
			)
			beltDef.Friction = 0.9
			beltDef.SurfaceVel = physics3d.Vec3{X: 4.0}
			crateDef := physics3d.NewDynamicBody(
				physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
				physics3d.Vec3{Y: 0.52},
				1.0,
			)
			crateDef.Friction = 0.9
			crateDef.LinearDamping = 0
			var crate *physics3d.Body
			if conveyorFirst {
				w.AddBody(beltDef)
				crate = w.AddBody(crateDef)
			} else {
				crate = w.AddBody(crateDef)
				w.AddBody(beltDef)
			}
			for range 60 {
				w.Step(dt)
			}
			return crate.Pos.X, crate.Vel.X
		}
		pos1, vel1 := run(true)
		pos2, vel2 := run(false)
		if !(pos1 >= 2.0) || !(pos2 >= 2.0) || !(math.Abs(float64(pos1-pos2)) <= 1e-3) || !(math.Abs(float64(vel1-vel2)) <= 1e-3) {
			t.Fatalf("SurfaceVel asymmetric between BodyA/BodyB order: first=(%v,%v) second=(%v,%v)", pos1, vel1, pos2, vel2)
		}
	})

	t.Run("ApplyImpulseAtPoint guards non-finite cross-product overflow", func(t *testing.T) {
		w := physics3d.NewWorld()
		b := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.5}), physics3d.Vec3{}, 1.0))
		b.ApplyImpulseAtPoint(physics3d.Vec3{X: 1e30}, physics3d.Vec3{Y: 1e30})
		if math.IsNaN(float64(b.Vel.X)) || math.IsInf(float64(b.Vel.X), 0) ||
			math.IsNaN(float64(b.AngVel.Z)) || math.IsInf(float64(b.AngVel.Z), 0) {
			t.Fatalf("ApplyImpulseAtPoint overflow poisoned body: Vel=%+v AngVel=%+v", b.Vel, b.AngVel)
		}
	})
}
