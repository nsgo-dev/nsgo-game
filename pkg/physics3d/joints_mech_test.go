package physics3d_test

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

func TestGearJointCouplingRatioReactionAndBreak(t *testing.T) {
	const dt = time.Second / 60

	t.Run("ExternalAndInternalRatiosAndBevelAxes", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			axisA physics3d.Vec3
			axisB physics3d.Vec3
			ratio float32
		}{
			{"External2to1", physics3d.Vec3{Z: 1}, physics3d.Vec3{Z: 1}, 2.0},
			{"InternalBeltNeg1_5", physics3d.Vec3{Z: 1}, physics3d.Vec3{Z: 1}, -1.5},
			{"BevelOrthogonal", physics3d.Vec3{X: 1}, physics3d.Vec3{Y: 1}, 1.25},
		} {
			t.Run(tc.name, func(t *testing.T) {
				w := physics3d.NewWorld()
				w.Gravity = physics3d.Vec3{}
				w.SolverIterations = 12

				gA := w.AddBody(physics3d.NewDynamicBody(
					physics3d.CylinderShape(physics3d.Cylinder{A: tc.axisA.Scale(-0.2), B: tc.axisA.Scale(0.2), Radius: 0.5}),
					physics3d.Vec3{},
					2.0,
				))
				gB := w.AddBody(physics3d.NewDynamicBody(
					physics3d.CylinderShape(physics3d.Cylinder{A: tc.axisB.Scale(-0.2), B: tc.axisB.Scale(0.2), Radius: 0.5}),
					physics3d.Vec3{X: 2.0},
					2.0,
				))
				gA.AngularDamping = 0
				gB.AngularDamping = 0

				hA := physics3d.NewHingeJoint(nil, gA, physics3d.Vec3{}, physics3d.Vec3{}, tc.axisA)
				hA.MotorTargetVel = 6.0
				hA.MotorMaxTorque = 20.0
				hB := physics3d.NewHingeJoint(nil, gB, physics3d.Vec3{X: 2.0}, physics3d.Vec3{}, tc.axisB)
				w.AddJoint(hA)
				w.AddJoint(hB)

				gear, err := physics3d.NewGearJoint(gA, gB, tc.axisA, tc.axisB, tc.ratio)
				if err != nil {
					t.Fatalf("NewGearJoint: %v", err)
				}
				w.AddJoint(gear)

				for range 120 {
					w.Step(dt)
				}

				angA := gear.AngleA()
				angB := gear.AngleB()
				if !(math.Abs(float64(angA)) >= 3.0) {
					t.Fatalf("gear A barely rotated: angleA=%v", angA)
				}
				wantB := -angA / tc.ratio
				if diff := math.Abs(float64(angB - wantB)); !(diff <= 0.05) {
					t.Fatalf("gear angleB=%v, want %v (angleA=%v, ratio=%v, phaseErr=%v)", angB, wantB, angA, tc.ratio, gear.PhaseError())
				}
				wA := gA.AngVel.Dot(tc.axisA.Norm())
				wB := gB.AngVel.Dot(tc.axisB.Norm())
				if errVel := math.Abs(float64(wA + tc.ratio*wB)); !(errVel <= 0.05) {
					t.Fatalf("gear velocity coupling err=%v (wA=%v, wB=%v, ratio=%v)", errVel, wA, wB, tc.ratio)
				}
			})
		}
	})

	t.Run("ReactionTorqueAndBreak", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.Gravity = physics3d.Vec3{}

		gA := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.4}), physics3d.Vec3{}, 2.0))
		gB := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.4}), physics3d.Vec3{X: 2}, 2.0))
		w.AddJoint(physics3d.NewHingeJoint(nil, gA, physics3d.Vec3{}, physics3d.Vec3{}, physics3d.Vec3{Y: 1}))
		w.AddJoint(physics3d.NewHingeJoint(nil, gB, physics3d.Vec3{X: 2}, physics3d.Vec3{}, physics3d.Vec3{Y: 1}))

		gear, err := physics3d.NewGearJoint(gA, gB, physics3d.Vec3{Y: 1}, physics3d.Vec3{Y: 1}, 2.0)
		if err != nil {
			t.Fatalf("NewGearJoint: %v", err)
		}
		gear.BreakTorque = 15.0
		w.AddJoint(gear)

		broke := false
		w.OnJointBreak = func(ev physics3d.JointBreakEvent) {
			if ev.Joint == gear {
				broke = true
			}
		}

		// Gentle spin should keep gear intact and produce non-zero reaction torque.
		gA.ApplyAngularImpulse(physics3d.Vec3{Y: 0.05})
		w.Step(dt)
		if gear.Broken() || broke {
			t.Fatal("gear broke under gentle impulse")
		}
		if !(gear.ReactionTorque().Len() > 0) {
			t.Fatal("expected non-zero gear reaction torque")
		}

		// Large shock should break the gear.
		gA.ApplyAngularImpulse(physics3d.Vec3{Y: 20.0})
		w.Step(dt)
		if !gear.Broken() || !broke {
			t.Fatalf("expected gear to break under shock (reactionTorque=%v)", gear.ReactionTorque().Len())
		}
	})

	t.Run("Validation", func(t *testing.T) {
		w := physics3d.NewWorld()
		st1 := w.AddBody(physics3d.NewStaticBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.5}), physics3d.Vec3{}))
		st2 := w.AddBody(physics3d.NewStaticBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.5}), physics3d.Vec3{X: 2}))
		dyn := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.5}), physics3d.Vec3{X: 4}, 1.0))

		if _, err := physics3d.NewGearJoint(nil, dyn, physics3d.Vec3{Y: 1}, physics3d.Vec3{Y: 1}, 1); err == nil {
			t.Fatal("expected error for nil BodyA")
		}
		if _, err := physics3d.NewGearJoint(dyn, dyn, physics3d.Vec3{Y: 1}, physics3d.Vec3{Y: 1}, 1); err == nil {
			t.Fatal("expected error for identical bodies")
		}
		if _, err := physics3d.NewGearJoint(st1, st2, physics3d.Vec3{Y: 1}, physics3d.Vec3{Y: 1}, 1); err == nil {
			t.Fatal("expected error for two static bodies")
		}
		if _, err := physics3d.NewGearJoint(st1, dyn, physics3d.Vec3{}, physics3d.Vec3{Y: 1}, 1); err == nil {
			t.Fatal("expected error for zero LocalAxisA")
		}
		if _, err := physics3d.NewGearJoint(st1, dyn, physics3d.Vec3{Y: 1}, physics3d.Vec3{X: float32(math.NaN())}, 1); err == nil {
			t.Fatal("expected error for NaN LocalAxisB")
		}
		if _, err := physics3d.NewGearJoint(st1, dyn, physics3d.Vec3{Y: 1}, physics3d.Vec3{Y: 1}, 0); err == nil {
			t.Fatal("expected error for zero Ratio")
		}
		if _, err := physics3d.NewGearJoint(st1, dyn, physics3d.Vec3{Y: 1}, physics3d.Vec3{Y: 1}, float32(math.Inf(1))); err == nil {
			t.Fatal("expected error for Inf Ratio")
		}
	})
}

func TestRackAndPinionJointCouplingReactionAndBreak(t *testing.T) {
	const dt = time.Second / 60

	t.Run("PinionDrivesRackAndRackDrivesPinion", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			ratio       float32
			drivePinion bool
		}{
			{"PinionDrivesRackPos", 0.5, true},
			{"PinionDrivesRackNeg", -0.4, true},
			{"RackDrivesPinion", 0.5, false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				w := physics3d.NewWorld()
				w.Gravity = physics3d.Vec3{}
				w.SolverIterations = 12

				pinion := w.AddBody(physics3d.NewDynamicBody(
					physics3d.CylinderShape(physics3d.VerticalCylinder(physics3d.Vec3{}, 0.5, 0.2)),
					physics3d.Vec3{},
					2.0,
				))
				rack := w.AddBody(physics3d.NewDynamicBody(
					physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1.5, Y: 0.15, Z: 0.15}}),
					physics3d.Vec3{Y: -0.7},
					2.0,
				))
				pinion.AngularDamping = 0
				rack.LinearDamping = 0

				hinge := physics3d.NewHingeJoint(nil, pinion, physics3d.Vec3{}, physics3d.Vec3{}, physics3d.Vec3{Z: 1})
				slider := physics3d.NewSliderJoint(nil, rack, physics3d.Vec3{Y: -0.7}, physics3d.Vec3{}, physics3d.Vec3{X: 1})
				if tc.drivePinion {
					hinge.MotorTargetVel = 4.0
					hinge.MotorMaxTorque = 20.0
				} else {
					slider.MotorTargetVel = 2.0
					slider.MotorMaxForce = 20.0
				}
				w.AddJoint(hinge)
				w.AddJoint(slider)

				rp, err := physics3d.NewRackAndPinionJoint(pinion, rack, physics3d.Vec3{Z: 1}, physics3d.Vec3{X: 1}, tc.ratio)
				if err != nil {
					t.Fatalf("NewRackAndPinionJoint: %v", err)
				}
				w.AddJoint(rp)

				for range 90 {
					w.Step(dt)
				}

				ang := rp.PinionAngle()
				tr := rp.RackTranslation()
				if !(math.Abs(float64(ang)) >= 1.0) || !(math.Abs(float64(tr)) >= 0.4) {
					t.Fatalf("insufficient motion: angle=%v, translation=%v", ang, tr)
				}
				if errPos := math.Abs(float64(tr - tc.ratio*ang)); !(errPos <= 0.03) {
					t.Fatalf("rack-and-pinion phase mismatch: tr=%v, ratio*ang=%v (err=%v)", tr, tc.ratio*ang, errPos)
				}
				if errVel := math.Abs(float64(rack.Vel.X - tc.ratio*pinion.AngVel.Z)); !(errVel <= 0.05) {
					t.Fatalf("rack-and-pinion velocity mismatch: vRack=%v, ratio*wPinion=%v", rack.Vel.X, tc.ratio*pinion.AngVel.Z)
				}
			})
		}
	})

	t.Run("BreakForceAndValidation", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.Gravity = physics3d.Vec3{}

		pinion := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.4}), physics3d.Vec3{}, 2.0))
		rack := w.AddBody(physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.2, Z: 0.2}}), physics3d.Vec3{Y: -1}, 2.0))
		w.AddJoint(physics3d.NewHingeJoint(nil, pinion, physics3d.Vec3{}, physics3d.Vec3{}, physics3d.Vec3{Z: 1}))
		w.AddJoint(physics3d.NewSliderJoint(nil, rack, physics3d.Vec3{Y: -1}, physics3d.Vec3{}, physics3d.Vec3{X: 1}))

		rp, err := physics3d.NewRackAndPinionJoint(pinion, rack, physics3d.Vec3{Z: 1}, physics3d.Vec3{X: 1}, 0.5)
		if err != nil {
			t.Fatalf("NewRackAndPinionJoint: %v", err)
		}
		rp.BreakForce = 20.0
		w.AddJoint(rp)

		rack.ApplyImpulse(physics3d.Vec3{X: 15.0})
		w.Step(dt)
		if !rp.Broken() {
			t.Fatalf("expected RackAndPinionJoint to break under shock (reactionForce=%v)", rp.ReactionForce().Len())
		}

		// Validation rejections.
		if _, err := physics3d.NewRackAndPinionJoint(pinion, rack, physics3d.Vec3{}, physics3d.Vec3{X: 1}, 0.5); err == nil {
			t.Fatal("expected error for zero pinion axis")
		}
		if _, err := physics3d.NewRackAndPinionJoint(pinion, rack, physics3d.Vec3{Z: 1}, physics3d.Vec3{X: 1}, 0); err == nil {
			t.Fatal("expected error for zero ratio")
		}
		if _, err := physics3d.NewRackAndPinionJoint(pinion, nil, physics3d.Vec3{Z: 1}, physics3d.Vec3{X: 1}, 0.5); err == nil {
			t.Fatal("expected error for nil rack")
		}
	})
}

func TestPulleyJointMechanicalAdvantageLimitsAndBreak(t *testing.T) {
	const dt = time.Second / 60

	t.Run("StaticEquilibrium2to1Ratio", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.Gravity = physics3d.Vec3{Y: -10.0}
		w.SolverIterations = 12

		// Mass A = 1 kg, Mass B = 2 kg, Ratio = 2.0 => tension on B is 2*tension on A => exact static equilibrium!
		a := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.3}), physics3d.Vec3{X: 0, Y: 5}, 1.0))
		b := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.3}), physics3d.Vec3{X: 4, Y: 5}, 2.0))
		a.LinearDamping = 0
		b.LinearDamping = 0

		sheaveA := physics3d.Vec3{X: 0, Y: 10}
		sheaveB := physics3d.Vec3{X: 4, Y: 10}
		// Initial weighted length = 5 + 2*5 = 15.
		pj, err := physics3d.NewPulleyJoint(a, b, physics3d.Vec3{}, physics3d.Vec3{}, sheaveA, sheaveB, 2.0, 15.0, 15.0)
		if err != nil {
			t.Fatalf("NewPulleyJoint: %v", err)
		}
		w.AddJoint(pj)

		w.Step(dt)
		// Reaction force on B while awake should equal B's weight (20 N).
		if rf := pj.ReactionForce().Len(); !(math.Abs(float64(rf-20.0)) <= 1.0) {
			t.Fatalf("pulley reaction force on B = %v N, want ~20 N", rf)
		}
		for range 119 {
			w.Step(dt)
		}
		if !(math.Abs(float64(a.Pos.Y-5.0)) <= 0.03) || !(math.Abs(float64(b.Pos.Y-5.0)) <= 0.03) {
			t.Fatalf("2:1 pulley equilibrium drifted: a.Y=%v, b.Y=%v, want 5.0", a.Pos.Y, b.Pos.Y)
		}
	})

	t.Run("DynamicAccelerationAndRatio", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.Gravity = physics3d.Vec3{Y: -10.0}
		w.SolverIterations = 12

		// Equal 2 kg masses with Ratio = 2.0 => analytical: a_A = -4 m/s^2 (down), a_B = +2 m/s^2 (up).
		a := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.25}), physics3d.Vec3{X: 0, Y: 6}, 2.0))
		b := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.25}), physics3d.Vec3{X: 4, Y: 4}, 2.0))
		a.LinearDamping = 0
		b.LinearDamping = 0

		sheaveA := physics3d.Vec3{X: 0, Y: 10}
		sheaveB := physics3d.Vec3{X: 4, Y: 10}
		// Initial weighted length = 4 + 2*6 = 16.
		pj, err := physics3d.NewPulleyJoint(a, b, physics3d.Vec3{}, physics3d.Vec3{}, sheaveA, sheaveB, 2.0, 16.0, 16.0)
		if err != nil {
			t.Fatalf("NewPulleyJoint: %v", err)
		}
		w.AddJoint(pj)

		// Step 0.5 seconds (30 steps): dyA = -0.5*4*0.25 = -0.5, dyB = +0.5*2*0.25 = +0.25.
		for range 30 {
			w.Step(dt)
		}
		dyA := a.Pos.Y - 6.0
		dyB := b.Pos.Y - 4.0
		if !(math.Abs(float64(dyA-(-0.5))) <= 0.05) || !(math.Abs(float64(dyB-0.25)) <= 0.05) {
			t.Fatalf("2:1 pulley dynamics: dyA=%v (want -0.5), dyB=%v (want +0.25)", dyA, dyB)
		}
		if errLen := math.Abs(float64(pj.CurrentLength() - 16.0)); !(errLen <= 0.02) {
			t.Fatalf("pulley weighted length drifted to %v, want 16.0", pj.CurrentLength())
		}
	})

	t.Run("BreakForceAndValidation", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.Gravity = physics3d.Vec3{Y: -10.0}
		a := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.3}), physics3d.Vec3{X: 0, Y: 5}, 10.0))
		b := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.3}), physics3d.Vec3{X: 4, Y: 5}, 10.0))

		pj, err := physics3d.NewPulleyJoint(a, b, physics3d.Vec3{}, physics3d.Vec3{}, physics3d.Vec3{X: 0, Y: 10}, physics3d.Vec3{X: 4, Y: 10}, 1.0, 10.0, 10.0)
		if err != nil {
			t.Fatalf("NewPulleyJoint: %v", err)
		}
		pj.BreakForce = 50.0 // weight is 100 N -> breaks immediately!
		w.AddJoint(pj)
		w.Step(dt)
		if !pj.Broken() {
			t.Fatalf("expected pulley to break under 100 N load with BreakForce=50 N")
		}

		// Validation rejections.
		if _, err := physics3d.NewPulleyJoint(a, b, physics3d.Vec3{}, physics3d.Vec3{}, physics3d.Vec3{}, physics3d.Vec3{X: 4}, 0, 0, 10); err == nil {
			t.Fatal("expected error for zero ratio")
		}
		if _, err := physics3d.NewPulleyJoint(a, b, physics3d.Vec3{}, physics3d.Vec3{}, physics3d.Vec3{}, physics3d.Vec3{X: 4}, -1, 0, 10); err == nil {
			t.Fatal("expected error for negative ratio")
		}
		if _, err := physics3d.NewPulleyJoint(a, b, physics3d.Vec3{}, physics3d.Vec3{}, physics3d.Vec3{}, physics3d.Vec3{X: 4}, 1, 5, 3); err == nil {
			t.Fatal("expected error for minLength > maxLength")
		}
		if _, err := physics3d.NewPulleyJoint(a, b, physics3d.Vec3{}, physics3d.Vec3{}, physics3d.Vec3{X: float32(math.NaN())}, physics3d.Vec3{X: 4}, 1, 0, 10); err == nil {
			t.Fatal("expected error for NaN world anchor")
		}
	})
}

func TestPathJointPolylineAndCurvePath3D(t *testing.T) {
	const dt = time.Second / 60

	t.Run("CurvePath3DClosedLoopWithMotorAndFullRMF", func(t *testing.T) {
		// Build a closed circular math3d.CurvePath3D in the XZ plane (radius 3).
		arc := math3d.NewArcCurve3D(
			math3d.Vec3Zero(),
			math3d.Vec3{X: 1},
			math3d.Vec3{Z: 1},
			3.0, 0, float32(2*math.Pi), false,
		)
		cp := math3d.NewCurvePath3D([]math3d.Curve3D{arc}, true)

		w := physics3d.NewWorld()
		w.Gravity = physics3d.Vec3{}
		w.SolverIterations = 12

		start := cp.PointAtDistance(0)
		rider := w.AddBody(physics3d.NewDynamicBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.2, Y: 0.2, Z: 0.4}}),
			physics3d.Vec3{X: start.X, Y: start.Y, Z: start.Z},
			1.5,
		))
		rider.LinearDamping = 0
		rider.AngularDamping = 0

		pj, err := physics3d.NewPathJointFromCurve(nil, rider, physics3d.Vec3{}, cp, 64)
		if err != nil {
			t.Fatalf("NewPathJointFromCurve: %v", err)
		}
		pj.RotationMode = physics3d.PathRotationFull
		pj.MotorTargetVel = 6.0
		pj.MotorMaxForce = 40.0
		w.AddJoint(pj)

		// Drive for more than one full revolution (circumference = 2*pi*3 ≈ 18.85 m, at 6 m/s => ~3.14 s; 240 steps = 4 s).
		for step := range 240 {
			w.Step(dt)
			// Rider must stay strictly on the radius-3 circle in the XZ plane.
			rad := float32(math.Hypot(float64(rider.Pos.X), float64(rider.Pos.Z)))
			if !(math.Abs(float64(rad-3.0)) <= 0.08) || !(math.Abs(float64(rider.Pos.Y)) <= 0.05) {
				t.Fatalf("step %d: rider drifted off curve: pos=%+v (rad=%v, want 3.0)", step, rider.Pos, rad)
			}
			// After initial orientation snap, rider's local -Z forward must align with the curve tangent!
			if step > 10 {
				wantTan := pj.TangentAtDistance(pj.PathPosition())
				gotFwd := rider.Rot.RotateVec(physics3d.Vec3{Z: -1}).Norm()
				if dot := gotFwd.Dot(wantTan); !(dot >= 0.95) {
					t.Fatalf("step %d: rider forward %+v misaligned with tangent %+v (dot=%v)", step, gotFwd, wantTan, dot)
				}
			}
		}

		// Verify unwrapped distance exceeded one full loop.
		if dist, pathLen := pj.Distance(), pj.PathLength(); !(dist > pathLen+2.0) {
			t.Fatalf("closed-loop unwrapped Distance() = %v, want > PathLength (%v) + 2", dist, pathLen)
		}
	})

	t.Run("OpenPathDriveLimitsTangentAndBreak", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.Gravity = physics3d.Vec3{}
		w.SolverIterations = 12

		pts := []physics3d.Vec3{
			{X: 0, Y: 0, Z: 0},
			{X: 3, Y: 0, Z: 0},
			{X: 3, Y: 0, Z: 3},
		}
		rider := w.AddBody(physics3d.NewDynamicBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.2, Y: 0.2, Z: 0.2}}),
			physics3d.Vec3{X: 0.5},
			1.0,
		))
		pj, err := physics3d.NewPathJoint(nil, rider, physics3d.Vec3{}, pts, false)
		if err != nil {
			t.Fatalf("NewPathJoint: %v", err)
		}
		pj.RotationMode = physics3d.PathRotationTangent
		pj.LocalForwardB = physics3d.Vec3{X: 1}
		pj.EnableLimits = true
		pj.MinDistance = 0.5
		pj.MaxDistance = 4.5
		pj.DriveTargetPos = 4.0
		pj.DriveStiffness = 40.0
		pj.DriveDamping = 10.0
		w.AddJoint(pj)

		for range 180 {
			w.Step(dt)
		}
		if !(math.Abs(float64(pj.PathPosition()-4.0)) <= 0.1) {
			t.Fatalf("path drive settled at %v, want ~4.0", pj.PathPosition())
		}
		// At s = 4.0 (1 m along the second segment toward +Z), tangent is +Z.
		gotFwd := rider.Rot.RotateVec(physics3d.Vec3{X: 1}).Norm()
		if dot := gotFwd.Dot(physics3d.Vec3{Z: 1}); !(dot >= 0.95) {
			t.Fatalf("tangent mode forward = %+v, want +Z (dot=%v)", gotFwd, dot)
		}

		// Push hard past MaxDistance -> must stay clamped at MaxDistance=4.5.
		pj.DriveTargetPos = 5.8
		for range 90 {
			w.Step(dt)
		}
		if pos := pj.PathPosition(); !(pos <= 4.58) {
			t.Fatalf("path limit exceeded: pos=%v, max=4.5", pos)
		}

		// Shock perpendicular to path breaks joint when BreakForce is set.
		pj.BreakForce = 30.0
		rider.ApplyImpulse(physics3d.Vec3{Y: 20.0})
		w.Step(dt)
		if !pj.Broken() {
			t.Fatalf("expected PathJoint to break under lateral shock (reactionForce=%v)", pj.ReactionForce().Len())
		}
	})

	t.Run("Validation", func(t *testing.T) {
		w := physics3d.NewWorld()
		dyn := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.3}), physics3d.Vec3{}, 1.0))

		if _, err := physics3d.NewPathJoint(nil, nil, physics3d.Vec3{}, []physics3d.Vec3{{}, {X: 1}}, false); err == nil {
			t.Fatal("expected error for nil BodyB")
		}
		if _, err := physics3d.NewPathJoint(nil, dyn, physics3d.Vec3{}, []physics3d.Vec3{{}}, false); err == nil {
			t.Fatal("expected error for < 2 points")
		}
		if _, err := physics3d.NewPathJoint(nil, dyn, physics3d.Vec3{}, []physics3d.Vec3{{X: 1}, {X: 1}}, false); err == nil {
			t.Fatal("expected error for zero-length path")
		}
		if _, err := physics3d.NewPathJoint(nil, dyn, physics3d.Vec3{}, []physics3d.Vec3{{X: float32(math.NaN())}, {X: 1}}, false); err == nil {
			t.Fatal("expected error for NaN point")
		}
		if _, err := physics3d.NewPathJointFromCurve(nil, dyn, physics3d.Vec3{}, nil, 16); err == nil {
			t.Fatal("expected error for nil curve")
		}
	})
}

func TestSwingTwistJointDrivesAndMotors(t *testing.T) {
	const dt = time.Second / 60

	t.Run("TargetOrientationDriveAndAntipodalInvariance", func(t *testing.T) {
		// Arbitrary large 3D target rotation (> 120 degrees) tested with both +q and -q.
		targetQ := physics3d.QuatFromAxisAngle(physics3d.Vec3{X: 1, Y: 0.6, Z: -0.4}.Norm(), 2.2)
		antipodalQ := physics3d.Quat{X: -targetQ.X, Y: -targetQ.Y, Z: -targetQ.Z, W: -targetQ.W}

		runDrive := func(q physics3d.Quat) (physics3d.Quat, float32) {
			w := physics3d.NewWorld()
			w.Gravity = physics3d.Vec3{}
			w.SolverIterations = 12

			anchor := w.AddBody(physics3d.NewStaticBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.1}), physics3d.Vec3{}))
			rod := w.AddBody(physics3d.NewDynamicBody(
				physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.15, Y: 0.5, Z: 0.15}}),
				physics3d.Vec3{Y: 0.5},
				1.5,
			))
			st := physics3d.NewSwingTwistJoint(anchor, rod, physics3d.Vec3{}, physics3d.Vec3{Y: -0.5}, physics3d.Vec3{Y: 1})
			st.DriveTargetRot = q
			st.DriveStiffness = 35.0
			st.DriveDamping = 8.0
			st.DriveMaxTorque = 15.0
			w.AddJoint(st)

			var peakTorque float32
			for range 180 {
				w.Step(dt)
				if trq := st.ReactionTorque().Len(); trq > peakTorque {
					peakTorque = trq
				}
			}
			return rod.Rot, peakTorque
		}

		rotPos, peakPos := runDrive(targetQ)
		rotNeg, peakNeg := runDrive(antipodalQ)

		if errAng := rotPos.AngleTo(targetQ); !(errAng <= 0.04) {
			t.Fatalf("SwingTwist orientation drive error = %v rad, want < 0.04", errAng)
		}
		if errAnti := rotPos.AngleTo(rotNeg); !(errAnti <= 1e-4) {
			t.Fatalf("antipodal target quaternion diverged by %v rad", errAnti)
		}
		if !(peakPos <= 15.5) || !(peakNeg <= 15.5) {
			t.Fatalf("SwingTwist drive torque exceeded DriveMaxTorque=15: peakPos=%v, peakNeg=%v", peakPos, peakNeg)
		}
	})

	t.Run("DriveRespectsAsymmetricSwingAndTwistLimits", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.Gravity = physics3d.Vec3{}
		w.SolverIterations = 12

		anchor := w.AddBody(physics3d.NewStaticBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.1}), physics3d.Vec3{}))
		rod := w.AddBody(physics3d.NewDynamicBody(
			physics3d.CapsuleShape(physics3d.VerticalCapsule(physics3d.Vec3{}, 0.08, 1.0)),
			physics3d.Vec3{Y: 0.5},
			1.0,
		))
		st := physics3d.NewSwingTwistJoint(anchor, rod, physics3d.Vec3{}, physics3d.Vec3{Y: -0.5}, physics3d.Vec3{Y: 1})
		st.PlaneAxisA = physics3d.Vec3{X: 1}
		st.PlaneAxisB = physics3d.Vec3{X: 1}
		st.EnableSwingLimits = true
		st.SwingMin1, st.SwingMax1 = -0.3, 0.5
		st.SwingMin2, st.SwingMax2 = -0.3, 0.4
		st.EnableTwistLimits = true
		st.MinTwist, st.MaxTwist = -0.35, 0.45
		// Target far outside both swing and twist limits!
		st.DriveTargetRot = physics3d.QuatFromAxisAngle(physics3d.Vec3{X: 1}, 1.4).Mul(physics3d.QuatFromAxisAngle(physics3d.Vec3{Y: 1}, 1.2)).Norm()
		st.DriveStiffness = 50.0
		st.DriveDamping = 6.0
		st.DriveMaxTorque = 25.0
		w.AddJoint(st)

		for range 120 {
			w.Step(dt)
			s1, s2 := st.SwingAngles()
			tw := st.TwistAngle()
			if !(s1 >= -0.38) || !(s1 <= 0.58) || !(s2 >= -0.38) || !(s2 <= 0.48) {
				t.Fatalf("driven swing (%v, %v) violated asymmetric limits", s1, s2)
			}
			if !(tw >= -0.43) || !(tw <= 0.53) {
				t.Fatalf("driven twist %v violated twist limits [-0.35, 0.45]", tw)
			}
		}
		s1, _ := st.SwingAngles()
		tw := st.TwistAngle()
		if !(s1 >= 0.35) || !(tw >= 0.30) {
			t.Fatalf("expected drive to push near upper limits, got s1=%v tw=%v", s1, tw)
		}
	})

	t.Run("AngularVelocityMotor", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.Gravity = physics3d.Vec3{}

		anchor := w.AddBody(physics3d.NewStaticBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.1}), physics3d.Vec3{}))
		rod := w.AddBody(physics3d.NewDynamicBody(
			physics3d.SphereShape(physics3d.Sphere{Radius: 0.3}),
			physics3d.Vec3{},
			1.0,
		))
		rod.AngularDamping = 0
		st := physics3d.NewSwingTwistJoint(anchor, rod, physics3d.Vec3{}, physics3d.Vec3{}, physics3d.Vec3{Y: 1})
		st.MotorTargetVel = physics3d.Vec3{X: 1.5, Y: 3.0, Z: -1.0}
		st.MotorMaxTorque = 10.0
		w.AddJoint(st)

		for range 60 {
			w.Step(dt)
		}
		if errV := rod.AngVel.Sub(st.MotorTargetVel).Len(); !(errV <= 0.05) {
			t.Fatalf("SwingTwist motor AngVel = %+v, want %+v", rod.AngVel, st.MotorTargetVel)
		}
	})
}

func TestSoftAndBouncyJointLimits(t *testing.T) {
	const dt = time.Second / 60

	t.Run("HingeSoftAndBouncy", func(t *testing.T) {
		// 1. Bouncy limit rebounds faster than rigid limit.
		runHinge := func(restitution float32) float32 {
			w := physics3d.NewWorld()
			w.Gravity = physics3d.Vec3{}
			arm := w.AddBody(physics3d.NewDynamicBody(
				physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.1, Z: 0.1}}),
				physics3d.Vec3{X: 0.5},
				1.0,
			))
			arm.AngularDamping = 0
			h := physics3d.NewHingeJoint(nil, arm, physics3d.Vec3{}, physics3d.Vec3{X: -0.5}, physics3d.Vec3{Y: 1})
			h.EnableLimits = true
			h.MinAngle = -1.0
			h.MaxAngle = 0.25
			h.LimitRestitution = restitution
			w.AddJoint(h)
			arm.AngVel = physics3d.Vec3{Y: 4.0}
			arm.Vel = arm.AngVel.Cross(physics3d.Vec3{X: 0.5})
			minVel := float32(4.0)
			for range 30 {
				w.Step(dt)
				minVel = min(minVel, arm.AngVel.Y)
			}
			return minVel
		}
		hardVel := runHinge(0)
		bouncyVel := runHinge(0.85)
		if !(bouncyVel <= -2.0) || !(bouncyVel < hardVel-1.5) {
			t.Fatalf("hinge bouncy limit did not rebound: hardVel=%v, bouncyVel=%v", hardVel, bouncyVel)
		}

		// 2. Soft limit deforms past MaxAngle under load and rebounds when released.
		w := physics3d.NewWorld()
		w.Gravity = physics3d.Vec3{}
		arm := w.AddBody(physics3d.NewDynamicBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.1, Z: 0.1}}),
			physics3d.Vec3{X: 0.5},
			1.0,
		))
		h := physics3d.NewHingeJoint(nil, arm, physics3d.Vec3{}, physics3d.Vec3{X: -0.5}, physics3d.Vec3{Y: 1})
		h.EnableLimits = true
		h.MinAngle = -1.0
		h.MaxAngle = 0.2
		h.LimitStiffness = 20.0
		h.LimitDamping = 3.0
		w.AddJoint(h)
		arm.AngVel = physics3d.Vec3{Y: 6.0}
		var maxAng float32
		for range 40 {
			w.Step(dt)
			if a := h.Angle(); math.IsNaN(float64(a)) || a > maxAng {
				maxAng = a
			}
		}
		if !(maxAng > 0.30) {
			t.Fatalf("hinge soft limit did not deform past MaxAngle=0.2: maxAng=%v", maxAng)
		}
		for range 90 {
			w.Step(dt)
		}
		if finalAng := h.Angle(); !(finalAng <= 0.23) {
			t.Fatalf("hinge soft limit did not rebound back to <= 0.2: finalAng=%v", finalAng)
		}
	})

	t.Run("SliderSoftAndBouncy", func(t *testing.T) {
		runSlider := func(restitution float32) float32 {
			w := physics3d.NewWorld()
			w.Gravity = physics3d.Vec3{}
			b := w.AddBody(physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.2, Y: 0.2, Z: 0.2}}), physics3d.Vec3{}, 1.0))
			b.LinearDamping = 0
			s := physics3d.NewSliderJoint(nil, b, physics3d.Vec3{}, physics3d.Vec3{}, physics3d.Vec3{X: 1})
			s.EnableLimits = true
			s.MinTranslation = -1.0
			s.MaxTranslation = 0.3
			s.LimitRestitution = restitution
			w.AddJoint(s)
			b.Vel = physics3d.Vec3{X: 5.0}
			minVel := float32(5.0)
			for range 30 {
				w.Step(dt)
				minVel = min(minVel, b.Vel.X)
			}
			return minVel
		}
		hardVel := runSlider(0)
		bouncyVel := runSlider(0.85)
		if !(bouncyVel <= -3.0) || !(bouncyVel < hardVel-2.0) {
			t.Fatalf("slider bouncy limit did not rebound: hardVel=%v, bouncyVel=%v", hardVel, bouncyVel)
		}

		// Soft limit deformation and rebound.
		w := physics3d.NewWorld()
		w.Gravity = physics3d.Vec3{}
		b := w.AddBody(physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.2, Y: 0.2, Z: 0.2}}), physics3d.Vec3{}, 1.0))
		s := physics3d.NewSliderJoint(nil, b, physics3d.Vec3{}, physics3d.Vec3{}, physics3d.Vec3{X: 1})
		s.EnableLimits = true
		s.MinTranslation = -1.0
		s.MaxTranslation = 0.2
		s.LimitStiffness = 25.0
		s.LimitDamping = 4.0
		w.AddJoint(s)
		b.Vel = physics3d.Vec3{X: 5.0}
		var peak float32
		for range 40 {
			w.Step(dt)
			if tr := s.Translation(); math.IsNaN(float64(tr)) || tr > peak {
				peak = tr
			}
		}
		if !(peak > 0.35) {
			t.Fatalf("slider soft limit did not deform past MaxTranslation=0.2: peak=%v", peak)
		}
		for range 90 {
			w.Step(dt)
		}
		if tr := s.Translation(); !(tr <= 0.23) {
			t.Fatalf("slider soft limit did not rebound back: final=%v", tr)
		}
	})

	t.Run("BallConeSoftAndBouncy", func(t *testing.T) {
		runBall := func(restitution float32) float32 {
			w := physics3d.NewWorld()
			w.Gravity = physics3d.Vec3{}
			rod := w.AddBody(physics3d.NewDynamicBody(physics3d.CapsuleShape(physics3d.VerticalCapsule(physics3d.Vec3{}, 0.1, 1.0)), physics3d.Vec3{Y: 0.5}, 1.0))
			rod.AngularDamping = 0
			bj := physics3d.NewBallJoint(nil, rod, physics3d.Vec3{}, physics3d.Vec3{Y: -0.5})
			bj.ConeLimit = 0.25
			bj.LimitRestitution = restitution
			w.AddJoint(bj)
			rod.AngVel = physics3d.Vec3{X: 5.0}
			rod.Vel = rod.AngVel.Cross(physics3d.Vec3{Y: 0.5})
			minVel := float32(5.0)
			for range 30 {
				w.Step(dt)
				minVel = min(minVel, rod.AngVel.X)
			}
			return minVel
		}
		hardVel := runBall(0)
		bouncyVel := runBall(0.85)
		if !(bouncyVel <= -2.0) || !(bouncyVel < hardVel-1.5) {
			t.Fatalf("ball cone bouncy limit did not rebound: hardVel=%v, bouncyVel=%v", hardVel, bouncyVel)
		}

		// Soft cone limit deforms past ConeLimit.
		w := physics3d.NewWorld()
		w.Gravity = physics3d.Vec3{}
		rod := w.AddBody(physics3d.NewDynamicBody(physics3d.CapsuleShape(physics3d.VerticalCapsule(physics3d.Vec3{}, 0.1, 1.0)), physics3d.Vec3{Y: 0.5}, 1.0))
		bj := physics3d.NewBallJoint(nil, rod, physics3d.Vec3{}, physics3d.Vec3{Y: -0.5})
		bj.ConeLimit = 0.2
		bj.LimitStiffness = 15.0
		bj.LimitDamping = 2.0
		w.AddJoint(bj)
		rod.AngVel = physics3d.Vec3{X: 6.0}
		var maxTheta float32
		for range 40 {
			w.Step(dt)
			wB := rod.Rot.RotateVec(physics3d.Vec3{Y: 1})
			th := float32(math.Acos(math.Max(-1, math.Min(1, float64(wB.Y)))))
			maxTheta = max(maxTheta, th)
		}
		if !(maxTheta > 0.30) {
			t.Fatalf("ball soft cone did not deform past ConeLimit=0.2: maxTheta=%v", maxTheta)
		}
	})

	t.Run("SwingTwistAndSixDOFSoftAndBouncy", func(t *testing.T) {
		// SwingTwist bouncy twist limit.
		w := physics3d.NewWorld()
		w.Gravity = physics3d.Vec3{}
		b := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.3}), physics3d.Vec3{}, 1.0))
		b.AngularDamping = 0
		st := physics3d.NewSwingTwistJoint(nil, b, physics3d.Vec3{}, physics3d.Vec3{}, physics3d.Vec3{Y: 1})
		st.EnableTwistLimits = true
		st.MinTwist, st.MaxTwist = -0.5, 0.25
		st.LimitRestitution = 0.85
		w.AddJoint(st)
		b.AngVel = physics3d.Vec3{Y: 5.0}
		minTwVel := float32(5.0)
		for range 30 {
			w.Step(dt)
			minTwVel = min(minTwVel, b.AngVel.Y)
		}
		if !(minTwVel <= -2.5) {
			t.Fatalf("SwingTwist bouncy twist limit did not rebound: minVel=%v", minTwVel)
		}

		// SixDOF soft linear limit + bouncy angular limit.
		w2 := physics3d.NewWorld()
		w2.Gravity = physics3d.Vec3{}
		b2 := w2.AddBody(physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.2, Y: 0.2, Z: 0.2}}), physics3d.Vec3{}, 1.0))
		b2.LinearDamping = 0
		b2.AngularDamping = 0
		six := physics3d.NewSixDOFJoint(nil, b2, physics3d.Vec3{}, physics3d.Vec3{})
		six.Linear[0] = physics3d.AxisConfig{Mode: physics3d.AxisLimited, Min: -1.0, Max: 0.2, LimitStiffness: 20.0, LimitDamping: 3.0}
		six.Linear[1] = physics3d.AxisConfig{Mode: physics3d.AxisLocked}
		six.Linear[2] = physics3d.AxisConfig{Mode: physics3d.AxisLocked}
		six.Angular[0] = physics3d.AxisConfig{Mode: physics3d.AxisLocked}
		six.Angular[1] = physics3d.AxisConfig{Mode: physics3d.AxisLimited, Min: -1.0, Max: 0.25, LimitRestitution: 0.85}
		six.Angular[2] = physics3d.AxisConfig{Mode: physics3d.AxisLocked}
		w2.AddJoint(six)
		b2.Vel = physics3d.Vec3{X: 5.0}
		b2.AngVel = physics3d.Vec3{Y: 5.0}
		var maxLin float32
		minAngVel := float32(5.0)
		for range 40 {
			w2.Step(dt)
			if x := six.LinearPosition().X; math.IsNaN(float64(x)) || x > maxLin {
				maxLin = x
			}
			minAngVel = min(minAngVel, b2.AngVel.Y)
		}
		if !(maxLin > 0.35) {
			t.Fatalf("SixDOF soft linear limit did not deform past 0.2: maxLin=%v", maxLin)
		}
		if !(minAngVel <= -2.5) {
			t.Fatalf("SixDOF bouncy angular limit did not rebound: minAngVel=%v", minAngVel)
		}
	})

	t.Run("PulleyAndPathSoftAndBouncy", func(t *testing.T) {
		// Pulley bouncy max length: check relative rope length rate Ldot = -vA.Y - vB.Y rebounds to -0.85 * 5.0 = -4.25.
		runPulley := func(restitution float32) float32 {
			w := physics3d.NewWorld()
			w.Gravity = physics3d.Vec3{}
			a := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.2}), physics3d.Vec3{X: 0, Y: 5}, 1.0))
			b := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.2}), physics3d.Vec3{X: 4, Y: 5}, 1.0))
			a.LinearDamping = 0
			b.LinearDamping = 0
			pj, err := physics3d.NewPulleyJoint(a, b, physics3d.Vec3{}, physics3d.Vec3{}, physics3d.Vec3{X: 0, Y: 10}, physics3d.Vec3{X: 4, Y: 10}, 1.0, 2.0, 10.3)
			if err != nil {
				t.Fatalf("NewPulleyJoint: %v", err)
			}
			pj.LimitRestitution = restitution
			w.AddJoint(pj)
			a.Vel = physics3d.Vec3{Y: -5.0}
			minLDot := float32(5.0)
			for range 30 {
				w.Step(dt)
				lDot := -a.Vel.Y - b.Vel.Y
				minLDot = min(minLDot, lDot)
			}
			return minLDot
		}
		hardLDot := runPulley(0)
		bouncyLDot := runPulley(0.85)
		if !(bouncyLDot <= -3.5) || !(bouncyLDot < hardLDot-3.0) {
			t.Fatalf("pulley bouncy limit did not rebound length rate: hardLDot=%v, bouncyLDot=%v", hardLDot, bouncyLDot)
		}

		// Path soft limit deforms past MaxDistance and rebounds.
		w2 := physics3d.NewWorld()
		w2.Gravity = physics3d.Vec3{}
		rider := w2.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.2}), physics3d.Vec3{X: 0.5}, 1.0))
		pathJ, err := physics3d.NewPathJoint(nil, rider, physics3d.Vec3{}, []physics3d.Vec3{{X: 0}, {X: 5}}, false)
		if err != nil {
			t.Fatalf("NewPathJoint: %v", err)
		}
		pathJ.EnableLimits = true
		pathJ.MinDistance = 0
		pathJ.MaxDistance = 1.0
		pathJ.LimitStiffness = 25.0
		pathJ.LimitDamping = 4.0
		w2.AddJoint(pathJ)
		rider.Vel = physics3d.Vec3{X: 5.0}
		var peakS float32
		for range 40 {
			w2.Step(dt)
			if s := pathJ.PathPosition(); math.IsNaN(float64(s)) || s > peakS {
				peakS = s
			}
		}
		if !(peakS > 1.15) {
			t.Fatalf("path soft limit did not deform past MaxDistance=1.0: peakS=%v", peakS)
		}
	})
}

func TestNewJointsDrivesSoftLimitsSnapshotRestoreChecksum(t *testing.T) {
	const dt = time.Second / 60

	w := physics3d.NewWorld()
	w.SolverIterations = 10

	// 1. GearJoint pair.
	gA := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.3}), physics3d.Vec3{X: -6, Y: 4}, 1.5))
	gB := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.3}), physics3d.Vec3{X: -4, Y: 4}, 1.5))
	hG := physics3d.NewHingeJoint(nil, gA, physics3d.Vec3{X: -6, Y: 4}, physics3d.Vec3{}, physics3d.Vec3{Z: 1})
	hG.MotorTargetVel = 4.0
	hG.MotorMaxTorque = 10.0
	hG.EnableLimits = true
	hG.MinAngle = -4.0
	hG.MaxAngle = 4.0
	hG.LimitRestitution = 0.6
	w.AddJoint(hG)
	w.AddJoint(physics3d.NewHingeJoint(nil, gB, physics3d.Vec3{X: -4, Y: 4}, physics3d.Vec3{}, physics3d.Vec3{Z: 1}))
	gear, err := physics3d.NewGearJoint(gA, gB, physics3d.Vec3{Z: 1}, physics3d.Vec3{Z: 1}, 2.0)
	if err != nil {
		t.Fatalf("NewGearJoint: %v", err)
	}
	w.AddJoint(gear)

	// 2. RackAndPinionJoint pair.
	pinion := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.3}), physics3d.Vec3{X: -2, Y: 4}, 1.5))
	rack := w.AddBody(physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.2, Z: 0.2}}), physics3d.Vec3{X: -2, Y: 3}, 1.5))
	w.AddJoint(physics3d.NewHingeJoint(nil, pinion, physics3d.Vec3{X: -2, Y: 4}, physics3d.Vec3{}, physics3d.Vec3{Z: 1}))
	rackSlider := physics3d.NewSliderJoint(nil, rack, physics3d.Vec3{X: -2, Y: 3}, physics3d.Vec3{}, physics3d.Vec3{X: 1})
	rackSlider.EnableLimits = true
	rackSlider.MinTranslation = -2.0
	rackSlider.MaxTranslation = 2.0
	rackSlider.LimitStiffness = 30.0
	rackSlider.LimitDamping = 4.0
	w.AddJoint(rackSlider)
	rp, err := physics3d.NewRackAndPinionJoint(pinion, rack, physics3d.Vec3{Z: 1}, physics3d.Vec3{X: 1}, 0.5)
	if err != nil {
		t.Fatalf("NewRackAndPinionJoint: %v", err)
	}
	w.AddJoint(rp)
	pinion.AngVel = physics3d.Vec3{Z: 3.0}

	// 3. PulleyJoint pair with soft limits.
	pA := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.25}), physics3d.Vec3{X: 1, Y: 3}, 1.2))
	pB := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.25}), physics3d.Vec3{X: 3, Y: 3}, 2.0))
	pulley, err := physics3d.NewPulleyJoint(pA, pB, physics3d.Vec3{}, physics3d.Vec3{}, physics3d.Vec3{X: 1, Y: 6}, physics3d.Vec3{X: 3, Y: 6}, 1.5, 4.0, 7.5)
	if err != nil {
		t.Fatalf("NewPulleyJoint: %v", err)
	}
	pulley.LimitStiffness = 50.0
	pulley.LimitDamping = 5.0
	w.AddJoint(pulley)

	// 4. PathJoint on CurvePath3D with full RMF and motor.
	cp := math3d.NewCurvePath3D([]math3d.Curve3D{
		math3d.NewLineCurve3D(math3d.Vec3{X: 5, Y: 3, Z: 0}, math3d.Vec3{X: 8, Y: 3, Z: 0}),
		math3d.NewLineCurve3D(math3d.Vec3{X: 8, Y: 3, Z: 0}, math3d.Vec3{X: 8, Y: 3, Z: 3}),
	}, false)
	rider := w.AddBody(physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.2, Y: 0.2, Z: 0.3}}), physics3d.Vec3{X: 5.5, Y: 3}, 1.0))
	pathJ, err := physics3d.NewPathJointFromCurve(nil, rider, physics3d.Vec3{}, cp, 16)
	if err != nil {
		t.Fatalf("NewPathJointFromCurve: %v", err)
	}
	pathJ.RotationMode = physics3d.PathRotationFull
	pathJ.MotorTargetVel = 2.0
	pathJ.MotorMaxForce = 15.0
	pathJ.LimitRestitution = 0.5
	w.AddJoint(pathJ)

	// 5. Driven SwingTwistJoint with soft limits + bouncy BallJoint + soft SixDOFJoint.
	stBody := w.AddBody(physics3d.NewDynamicBody(physics3d.CapsuleShape(physics3d.VerticalCapsule(physics3d.Vec3{}, 0.1, 0.8)), physics3d.Vec3{X: 0, Y: 2, Z: -4}, 1.0))
	st := physics3d.NewSwingTwistJoint(nil, stBody, physics3d.Vec3{X: 0, Y: 2.5, Z: -4}, physics3d.Vec3{Y: 0.5}, physics3d.Vec3{Y: -1})
	st.EnableSwingLimits = true
	st.SwingMin1, st.SwingMax1 = -0.4, 0.6
	st.SwingMin2, st.SwingMax2 = -0.4, 0.5
	st.EnableTwistLimits = true
	st.MinTwist, st.MaxTwist = -0.4, 0.4
	st.LimitStiffness = 25.0
	st.LimitDamping = 3.0
	st.DriveTargetRot = physics3d.QuatFromAxisAngle(physics3d.Vec3{X: 1, Y: 0.5}.Norm(), 0.7)
	st.DriveStiffness = 30.0
	st.DriveDamping = 4.0
	st.DriveMaxTorque = 12.0
	w.AddJoint(st)

	ballBody := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.25}), physics3d.Vec3{X: 3, Y: 2, Z: -4}, 1.0))
	bj := physics3d.NewBallJoint(nil, ballBody, physics3d.Vec3{X: 3, Y: 3, Z: -4}, physics3d.Vec3{Y: 1})
	bj.ConeLimit = 0.4
	bj.LimitRestitution = 0.7
	w.AddJoint(bj)
	ballBody.AngVel = physics3d.Vec3{X: 3.0}

	sixBody := w.AddBody(physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.2, Y: 0.2, Z: 0.2}}), physics3d.Vec3{X: -3, Y: 2, Z: -4}, 1.0))
	six := physics3d.NewSixDOFJoint(nil, sixBody, physics3d.Vec3{X: -3, Y: 2, Z: -4}, physics3d.Vec3{})
	six.Linear[0] = physics3d.AxisConfig{Mode: physics3d.AxisLimited, Min: -0.5, Max: 0.5, LimitStiffness: 20.0, LimitDamping: 2.0}
	six.Linear[1] = physics3d.AxisConfig{Mode: physics3d.AxisLocked}
	six.Linear[2] = physics3d.AxisConfig{Mode: physics3d.AxisLocked}
	six.Angular[1] = physics3d.AxisConfig{Mode: physics3d.AxisLimited, Min: -0.5, Max: 0.5, LimitRestitution: 0.6}
	w.AddJoint(six)
	sixBody.Vel = physics3d.Vec3{X: 4.0}
	sixBody.AngVel = physics3d.Vec3{Y: 3.0}

	// Step 50 frames, snapshot, JSON round-trip, step 50 more frames.
	for range 50 {
		w.Step(dt)
	}
	snap := w.Save()
	snapChecksum := w.Checksum()

	// Verify checksum sensitivity to new fields.
	st.DriveStiffness += 1.0
	if w.Checksum() == snapChecksum {
		t.Fatal("Checksum did not change when SwingTwistJoint.DriveStiffness changed")
	}
	st.DriveStiffness -= 1.0

	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	var decoded physics3d.WorldSnapshot
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}

	for range 50 {
		w.Step(dt)
	}
	wantFinalChecksum := w.Checksum()

	// Restore in-place and into a fresh World.
	for _, freshMode := range []bool{false, true} {
		target := w
		if freshMode {
			target = physics3d.NewWorld()
		}
		if err := target.Restore(decoded); err != nil {
			t.Fatalf("Restore(fresh=%v): %v", freshMode, err)
		}
		if got := target.Checksum(); got != snapChecksum {
			t.Fatalf("restored checksum (fresh=%v) = %#x, want %#x", freshMode, got, snapChecksum)
		}
		for range 50 {
			target.Step(dt)
		}
		if got := target.Checksum(); got != wantFinalChecksum {
			t.Fatalf("final checksum after restore (fresh=%v) = %#x, want %#x", freshMode, got, wantFinalChecksum)
		}
	}
}

func TestGearAndRackMultiRevolutionUnwrapAndMidSpinRestore(t *testing.T) {
	const dt = time.Second / 60

	t.Run("GearMultiRevolution", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.Gravity = physics3d.Vec3{}
		w.SolverIterations = 12
		a := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.3}), physics3d.Vec3{X: -1}, 1.0))
		b := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.3}), physics3d.Vec3{X: 1}, 1.0))
		hA := physics3d.NewHingeJoint(nil, a, physics3d.Vec3{X: -1}, physics3d.Vec3{}, physics3d.Vec3{Z: 1})
		hA.MotorTargetVel = 12.0
		hA.MotorMaxTorque = 20.0
		w.AddJoint(hA)
		w.AddJoint(physics3d.NewHingeJoint(nil, b, physics3d.Vec3{X: 1}, physics3d.Vec3{}, physics3d.Vec3{Z: 1}))
		gear, err := physics3d.NewGearJoint(a, b, physics3d.Vec3{Z: 1}, physics3d.Vec3{Z: 1}, 2.0)
		if err != nil {
			t.Fatalf("NewGearJoint: %v", err)
		}
		w.AddJoint(gear)

		// Spin ~2 seconds (~24 rad > 3.8 full turns on A, ~12 rad on B), snapshot mid-spin, restore, continue.
		for range 120 {
			w.Step(dt)
		}
		if !(gear.AngleA() >= 3*2*math.Pi*0.85) {
			t.Fatalf("expected > 3 turns on gear A, got AngleA=%v rad", gear.AngleA())
		}
		if !(math.Abs(float64(gear.PhaseError())) <= 0.05) {
			t.Fatalf("gear multi-turn phase error = %v, want <= 0.05", gear.PhaseError())
		}
		snap := w.Save()
		midChecksum := w.Checksum()
		for range 60 {
			w.Step(dt)
		}
		finalChecksum := w.Checksum()
		if !(gear.AngleA() >= 3*2*math.Pi*1.2) {
			t.Fatalf("expected continued unwrapped spin > 3.6 turns, got %v rad", gear.AngleA())
		}

		fresh := physics3d.NewWorld()
		if err := fresh.Restore(snap); err != nil {
			t.Fatalf("Restore: %v", err)
		}
		if fresh.Checksum() != midChecksum {
			t.Fatalf("mid checksum mismatch: %#x != %#x", fresh.Checksum(), midChecksum)
		}
		for range 60 {
			fresh.Step(dt)
		}
		if fresh.Checksum() != finalChecksum {
			t.Fatalf("post-restore multi-turn checksum mismatch: %#x != %#x", fresh.Checksum(), finalChecksum)
		}
	})

	t.Run("RackAndPinionMultiRevolution", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.Gravity = physics3d.Vec3{}
		w.SolverIterations = 12
		pinion := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.3}), physics3d.Vec3{Y: 1}, 1.0))
		rack := w.AddBody(physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.4, Y: 0.2, Z: 0.2}}), physics3d.Vec3{}, 1.0))
		hP := physics3d.NewHingeJoint(nil, pinion, physics3d.Vec3{Y: 1}, physics3d.Vec3{}, physics3d.Vec3{Z: 1})
		hP.MotorTargetVel = 12.0
		hP.MotorMaxTorque = 25.0
		w.AddJoint(hP)
		w.AddJoint(physics3d.NewSliderJoint(nil, rack, physics3d.Vec3{}, physics3d.Vec3{}, physics3d.Vec3{X: 1}))
		rp, err := physics3d.NewRackAndPinionJoint(pinion, rack, physics3d.Vec3{Z: 1}, physics3d.Vec3{X: 1}, 0.25)
		if err != nil {
			t.Fatalf("NewRackAndPinionJoint: %v", err)
		}
		w.AddJoint(rp)

		for range 120 {
			w.Step(dt)
		}
		if !(rp.PinionAngle() >= 3*2*math.Pi*0.85) {
			t.Fatalf("expected > 3 turns on pinion, got PinionAngle=%v rad", rp.PinionAngle())
		}
		if !(math.Abs(float64(rp.PhaseError())) <= 0.05) {
			t.Fatalf("rack-and-pinion multi-turn phase error = %v, want <= 0.05", rp.PhaseError())
		}
		snap := w.Save()
		for range 45 {
			w.Step(dt)
		}
		wantChecksum := w.Checksum()

		fresh := physics3d.NewWorld()
		if err := fresh.Restore(snap); err != nil {
			t.Fatalf("Restore: %v", err)
		}
		for range 45 {
			fresh.Step(dt)
		}
		if fresh.Checksum() != wantChecksum {
			t.Fatalf("rack-and-pinion post-restore checksum mismatch: %#x != %#x", fresh.Checksum(), wantChecksum)
		}
	})
}

func TestPathJointCornerReverseOvershootDuplicatesAndNonFiniteQueries(t *testing.T) {
	const dt = time.Second / 60

	t.Run("CornerAndReverseAngularStability", func(t *testing.T) {
		for _, mode := range []physics3d.PathRotationMode{physics3d.PathRotationTangent, physics3d.PathRotationFull} {
			for _, speed := range []float32{3.0, -3.0} {
				w := physics3d.NewWorld()
				w.Gravity = physics3d.Vec3{}
				w.SolverIterations = 10
				start := physics3d.Vec3{X: 2.5, Y: 0, Z: 0}
				if speed < 0 {
					start = physics3d.Vec3{X: 3.0, Y: 0, Z: 0.5}
				}
				rider := w.AddBody(physics3d.NewDynamicBody(
					physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.2, Y: 0.2, Z: 0.3}}),
					start,
					1.0,
				))
				pts := []physics3d.Vec3{{X: 0}, {X: 3}, {X: 3, Z: 3}}
				pj, err := physics3d.NewPathJoint(nil, rider, physics3d.Vec3{}, pts, false)
				if err != nil {
					t.Fatalf("NewPathJoint: %v", err)
				}
				pj.RotationMode = mode
				pj.MotorTargetVel = speed
				pj.MotorMaxForce = 30.0
				w.AddJoint(pj)

				var maxAngSpeed float32
				for range 60 {
					w.Step(dt)
					if !isFiniteVec(rider.Pos) || !isFiniteVec(rider.AngVel) || !isFiniteQuat(rider.Rot) {
						t.Fatalf("mode=%d speed=%v: non-finite state", mode, speed)
					}
					if sp := rider.AngVel.Len(); math.IsNaN(float64(sp)) || sp > maxAngSpeed {
						maxAngSpeed = sp
					}
				}
				// Previously spiked to ~942 rad/s at sharp 90-deg corners; capped cleanly now.
				if !(maxAngSpeed <= 40.0) {
					t.Fatalf("mode=%d speed=%v: angular speed spike = %v rad/s, want <= 40", mode, speed, maxAngSpeed)
				}
			}
		}

		// Verify moving backward away from a 90-deg corner on a straight segment induces zero corner kick.
		w := physics3d.NewWorld()
		w.Gravity = physics3d.Vec3{}
		rider := w.AddBody(physics3d.NewDynamicBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.2, Y: 0.2, Z: 0.3}}),
			physics3d.Vec3{X: 2.995, Y: 0, Z: 0},
			1.0,
		))
		rider.Rot = physics3d.QuatFromTo(physics3d.Vec3{Z: -1}, physics3d.Vec3{X: 1})
		rider.Vel = physics3d.Vec3{X: -2.0}
		pj, err := physics3d.NewPathJoint(nil, rider, physics3d.Vec3{}, []physics3d.Vec3{{X: 0}, {X: 3}, {X: 3, Z: 3}}, false)
		if err != nil {
			t.Fatalf("NewPathJoint: %v", err)
		}
		pj.RotationMode = physics3d.PathRotationTangent
		w.AddJoint(pj)
		w.Step(dt)
		if !(rider.AngVel.Len() <= 1.0) {
			t.Fatalf("reverse travel away from corner got spurious AngVel=%v", rider.AngVel)
		}
	})

	t.Run("OpenPathEndpointOvershootRigidAndSoft", func(t *testing.T) {
		for _, stiffness := range []float32{0, 60.0} {
			for _, startX := range []float32{-0.8, 3.8} {
				w := physics3d.NewWorld()
				w.Gravity = physics3d.Vec3{}
				w.SolverIterations = 10
				rider := w.AddBody(physics3d.NewDynamicBody(
					physics3d.SphereShape(physics3d.Sphere{Radius: 0.2}),
					physics3d.Vec3{X: startX},
					1.0,
				))
				pj, err := physics3d.NewPathJoint(nil, rider, physics3d.Vec3{}, []physics3d.Vec3{{X: 0}, {X: 3}}, false)
				if err != nil {
					t.Fatalf("NewPathJoint: %v", err)
				}
				pj.LimitStiffness = stiffness
				if stiffness > 0 {
					pj.LimitDamping = 10.0
				}
				w.AddJoint(pj)

				// Before stepping, Distance reports signed overshoot (< 0 or > 3).
				if !(startX >= 0) && !(pj.Distance() < -0.5) {
					t.Fatalf("stiffness=%v startX=%v: expected negative Distance, got %v", stiffness, startX, pj.Distance())
				}
				if !(startX <= 3) && !(pj.Distance() > 3.5) {
					t.Fatalf("stiffness=%v startX=%v: expected Distance > 3.5, got %v", stiffness, startX, pj.Distance())
				}

				// Step 1: soft spring must accelerate an overshot rider inward toward [0, 3].
				w.Step(dt)
				if stiffness > 0 {
					if !(startX >= 0) && !(rider.Vel.X > 0) {
						t.Fatalf("stiffness=%v startX=%v: soft limit did not accelerate inward (+X), Vel.X=%v", stiffness, startX, rider.Vel.X)
					}
					if !(startX <= 3) && !(rider.Vel.X < 0) {
						t.Fatalf("stiffness=%v startX=%v: soft limit did not accelerate inward (-X), Vel.X=%v", stiffness, startX, rider.Vel.X)
					}
				}
				for range 59 {
					w.Step(dt)
				}
				if stiffness == 0 {
					wantX := float32(0)
					if startX > 3 {
						wantX = 3
					}
					if !(math.Abs(float64(rider.Pos.X-wantX)) <= 0.08) {
						t.Fatalf("rigid startX=%v: rider stranded at X=%v, want near %v", startX, rider.Pos.X, wantX)
					}
				} else {
					if !(rider.Pos.X >= -0.05) || !(rider.Pos.X <= 3.05) {
						t.Fatalf("soft startX=%v: rider remained outside [0, 3] at X=%v", startX, rider.Pos.X)
					}
				}
			}
		}
	})

	t.Run("DuplicateTrailingPointsAndNonFiniteQueries", func(t *testing.T) {
		rider := physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.2}), physics3d.Vec3{X: 3, Z: 3}, 1.0)
		pts := []physics3d.Vec3{{X: 0}, {X: 3}, {X: 3, Z: 3}, {X: 3, Z: 3}}
		pj, err := physics3d.NewPathJoint(nil, &rider, physics3d.Vec3{}, pts, false)
		if err != nil {
			t.Fatalf("NewPathJoint: %v", err)
		}
		// At the duplicate trailing vertex (s = PathLength), tangent must match the preceding segment (+Z), not segment 0 (+X).
		endTan := pj.TangentAtDistance(pj.PathLength())
		if !(endTan.Dot(physics3d.Vec3{Z: 1}) >= 0.99) {
			t.Fatalf("duplicate trailing point tangent = %v, want (0,0,1)", endTan)
		}

		// Open-path non-finite and out-of-range queries.
		nan32 := float32(math.NaN())
		posInf := float32(math.Inf(1))
		negInf := float32(math.Inf(-1))
		for _, s := range []float32{-10, pj.PathLength() + 10, nan32, posInf, negInf} {
			p := pj.PointAtDistance(s)
			tan := pj.TangentAtDistance(s)
			if !isFiniteVec(p) || !isFiniteVec(tan) || !(tan.LenSq() >= 0.5) {
				t.Fatalf("open query s=%v produced invalid point=%v tan=%v", s, p, tan)
			}
		}
		if p := pj.PointAtDistance(negInf); !(p.Sub(physics3d.Vec3{X: 0}).Len() <= 1e-4) {
			t.Fatalf("open PointAtDistance(-Inf) = %v, want start (0,0,0)", p)
		}
		if p := pj.PointAtDistance(posInf); !(p.Sub(physics3d.Vec3{X: 3, Z: 3}).Len() <= 1e-4) {
			t.Fatalf("open PointAtDistance(+Inf) = %v, want end (3,0,3)", p)
		}

		// Closed-path non-finite and out-of-range queries.
		closedPts := []physics3d.Vec3{{X: 0}, {X: 2}, {X: 2, Z: 2}, {X: 0, Z: 2}}
		cpj, err := physics3d.NewPathJoint(nil, &rider, physics3d.Vec3{}, closedPts, true)
		if err != nil {
			t.Fatalf("NewPathJoint closed: %v", err)
		}
		for _, s := range []float32{-5, cpj.PathLength() + 5, nan32, posInf, negInf} {
			p := cpj.PointAtDistance(s)
			tan := cpj.TangentAtDistance(s)
			if !isFiniteVec(p) || !isFiniteVec(tan) || !(tan.LenSq() >= 0.5) {
				t.Fatalf("closed query s=%v produced invalid point=%v tan=%v", s, p, tan)
			}
		}
	})
}

func TestPulleyZeroLengthSheaveAndMinLengthLimits(t *testing.T) {
	const dt = time.Second / 60

	t.Run("ZeroLengthAnchorToSheave", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.Gravity = physics3d.Vec3{}
		a := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.2}), physics3d.Vec3{X: 0, Y: 5}, 1.0))
		b := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.2}), physics3d.Vec3{X: 2, Y: 5}, 1.0))
		// Anchors coincide with sheaves (lenA = 0, lenB = 0).
		pj, err := physics3d.NewPulleyJoint(a, b, physics3d.Vec3{}, physics3d.Vec3{}, physics3d.Vec3{X: 0, Y: 5}, physics3d.Vec3{X: 2, Y: 5}, 1.0, 1.0, 4.0)
		if err != nil {
			t.Fatalf("NewPulleyJoint: %v", err)
		}
		w.AddJoint(pj)
		for range 10 {
			w.Step(dt)
		}
		if !isFiniteVec(a.Pos) || !isFiniteVec(a.Vel) || !isFiniteVec(b.Pos) || !isFiniteVec(b.Vel) {
			t.Fatalf("zero-length sheave produced non-finite kinematics: a=(%v,%v) b=(%v,%v)", a.Pos, a.Vel, b.Pos, b.Vel)
		}
	})

	t.Run("MinLengthBounceAndSoftLimit", func(t *testing.T) {
		runBounce := func(rest float32) float32 {
			w := physics3d.NewWorld()
			w.Gravity = physics3d.Vec3{}
			a := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.2}), physics3d.Vec3{X: 0, Y: 2.0}, 1.0))
			b := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.2}), physics3d.Vec3{X: 2, Y: 2.0}, 1.0))
			// Initial length = 2 + 2 = 4.0, MinLength = 4.0; drive bodies upward toward sheaves so length decreases.
			pj, err := physics3d.NewPulleyJoint(a, b, physics3d.Vec3{}, physics3d.Vec3{}, physics3d.Vec3{X: 0, Y: 4.0}, physics3d.Vec3{X: 2, Y: 4.0}, 1.0, 4.0, 8.0)
			if err != nil {
				t.Fatalf("NewPulleyJoint: %v", err)
			}
			pj.LimitRestitution = rest
			w.AddJoint(pj)
			a.Vel = physics3d.Vec3{Y: 3.0}
			b.Vel = physics3d.Vec3{Y: 2.0}
			w.Step(dt)
			// Outward rope rate Ldot = -vA.Y - vB.Y; rebound pushes bodies downward so Ldot > 0.
			return -a.Vel.Y - b.Vel.Y
		}
		hardLDot := runBounce(0)
		bouncyLDot := runBounce(0.85)
		if !(bouncyLDot >= 3.5) || !(bouncyLDot > hardLDot+3.0) {
			t.Fatalf("pulley MinLength bounce failed: hardLDot=%v bouncyLDot=%v", hardLDot, bouncyLDot)
		}

		// Soft MinLength limit compresses below MinLength and springs back.
		w := physics3d.NewWorld()
		w.Gravity = physics3d.Vec3{}
		a := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.2}), physics3d.Vec3{X: 0, Y: 2.0}, 1.0))
		b := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.2}), physics3d.Vec3{X: 2, Y: 2.0}, 1.0))
		pj, err := physics3d.NewPulleyJoint(a, b, physics3d.Vec3{}, physics3d.Vec3{}, physics3d.Vec3{X: 0, Y: 4.0}, physics3d.Vec3{X: 2, Y: 4.0}, 1.0, 4.0, 8.0)
		if err != nil {
			t.Fatalf("NewPulleyJoint: %v", err)
		}
		pj.LimitStiffness = 40.0
		pj.LimitDamping = 4.0
		w.AddJoint(pj)
		a.Vel = physics3d.Vec3{Y: 4.0}
		minSeen := float32(100)
		for range 30 {
			w.Step(dt)
			if cur := pj.CurrentLength(); math.IsNaN(float64(cur)) || cur < minSeen {
				minSeen = cur
			}
		}
		if !(minSeen < 3.85) {
			t.Fatalf("pulley soft MinLength did not compress below 4.0: minSeen=%v", minSeen)
		}
		for range 90 {
			w.Step(dt)
		}
		if cur := pj.CurrentLength(); !(cur >= 3.9) {
			t.Fatalf("pulley soft MinLength did not rebound toward 4.0: cur=%v", cur)
		}
	})
}

func TestSwingTwistEdgeCasesSoftSwingAndLockedAxis(t *testing.T) {
	const dt = time.Second / 60

	t.Run("HighStiffnessStability", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.Gravity = physics3d.Vec3{}
		w.SolverIterations = 10
		b := w.AddBody(physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.2, Y: 0.4, Z: 0.2}}), physics3d.Vec3{}, 1.0))
		st := physics3d.NewSwingTwistJoint(nil, b, physics3d.Vec3{}, physics3d.Vec3{}, physics3d.Vec3{X: 1})
		target := physics3d.QuatFromAxisAngle(physics3d.Vec3{Y: 1}, 0.8)
		st.DriveTargetRot = target
		st.DriveStiffness = 1e5
		st.DriveDamping = 500.0
		w.AddJoint(st)

		for range 60 {
			w.Step(dt)
			if !isFiniteQuat(b.Rot) || !isFiniteVec(b.AngVel) {
				t.Fatalf("high-stiffness drive produced non-finite state: rot=%v angVel=%v", b.Rot, b.AngVel)
			}
		}
		errQ := target.Mul(b.Rot.Conjugate()).Norm()
		if errQ.W < 0 {
			errQ = physics3d.Quat{X: -errQ.X, Y: -errQ.Y, Z: -errQ.Z, W: -errQ.W}
		}
		_, angErr := errQ.ToAxisAngle()
		if !(angErr <= 0.05) {
			t.Fatalf("high-stiffness drive did not converge: angErr=%v rad", angErr)
		}
	})

	t.Run("ZeroUnnormalizedAndNaNParams", func(t *testing.T) {
		nan32 := float32(math.NaN())
		posInf := float32(math.Inf(1))
		cases := []struct {
			name string
			cfg  func(*physics3d.SwingTwistJoint)
		}{
			{"zero_DriveTargetRot", func(st *physics3d.SwingTwistJoint) {
				st.DriveTargetRot = physics3d.Quat{}
				st.DriveStiffness = 20
				st.DriveDamping = 3
			}},
			{"unnormalized_DriveTargetRot", func(st *physics3d.SwingTwistJoint) {
				st.DriveTargetRot = physics3d.Quat{X: 0, Y: 3, Z: 0, W: 4}
				st.DriveStiffness = 20
				st.DriveDamping = 3
			}},
			{"nan_DriveTargetRot", func(st *physics3d.SwingTwistJoint) {
				st.DriveTargetRot = physics3d.Quat{X: nan32, W: 1}
				st.DriveStiffness = 20
				st.DriveDamping = 3
			}},
			{"nan_MotorTargetVel_and_inf_LimitStiffness", func(st *physics3d.SwingTwistJoint) {
				st.MotorTargetVel = physics3d.Vec3{X: nan32}
				st.MotorMaxTorque = 10
				st.EnableSwingLimits = true
				st.SwingMin1, st.SwingMax1 = -0.3, 0.3
				st.SwingMin2, st.SwingMax2 = -0.3, 0.3
				st.LimitStiffness = posInf
			}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				w := physics3d.NewWorld()
				w.Gravity = physics3d.Vec3{}
				b := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.3}), physics3d.Vec3{}, 1.0))
				b.Rot = physics3d.QuatFromAxisAngle(physics3d.Vec3{Y: 1}, 0.5)
				st := physics3d.NewSwingTwistJoint(nil, b, physics3d.Vec3{}, physics3d.Vec3{}, physics3d.Vec3{X: 1})
				tc.cfg(st)
				w.AddJoint(st)
				for range 15 {
					w.Step(dt)
					if !isFiniteQuat(b.Rot) || !isFiniteVec(b.AngVel) || !isFiniteVec(b.Pos) {
						t.Fatalf("non-finite kinematics for %s: rot=%v angVel=%v", tc.name, b.Rot, b.AngVel)
					}
				}
			})
		}
	})

	t.Run("SoftAndBouncySwingConeAndLockedAxis", func(t *testing.T) {
		// Bouncy swing cone limit rebounds faster than rigid zero-restitution limit.
		runSwingBounce := func(rest float32) float32 {
			w := physics3d.NewWorld()
			w.Gravity = physics3d.Vec3{}
			b := w.AddBody(physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.2, Y: 0.3, Z: 0.2}}), physics3d.Vec3{}, 1.0))
			st := physics3d.NewSwingTwistJoint(nil, b, physics3d.Vec3{}, physics3d.Vec3{}, physics3d.Vec3{X: 1})
			st.EnableSwingLimits = true
			st.SwingMin1, st.SwingMax1 = -0.4, 0.4
			st.SwingMin2, st.SwingMax2 = -0.4, 0.4
			st.LimitRestitution = rest
			w.AddJoint(st)
			b.Rot = physics3d.QuatFromAxisAngle(physics3d.Vec3{Y: 1}, 0.4)
			b.AngVel = physics3d.Vec3{Y: 5.0}
			w.Step(dt)
			return b.AngVel.Y
		}
		hardW := runSwingBounce(0)
		bouncyW := runSwingBounce(0.85)
		if !(bouncyW <= -2.5) || !(bouncyW < hardW-2.0) {
			t.Fatalf("SwingTwist bouncy swing cone failed: hardW=%v bouncyW=%v", hardW, bouncyW)
		}

		// Soft swing cone deforms past SwingMax2 while keeping locked axis 1 (SwingMin1==SwingMax1==0) rigidly corrected.
		w := physics3d.NewWorld()
		w.Gravity = physics3d.Vec3{}
		w.SolverIterations = 10
		b := w.AddBody(physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.2, Y: 0.3, Z: 0.2}}), physics3d.Vec3{}, 1.0))
		st := physics3d.NewSwingTwistJoint(nil, b, physics3d.Vec3{}, physics3d.Vec3{}, physics3d.Vec3{X: 1})
		st.TwistAxisB = physics3d.Vec3{X: 1}
		st.PlaneAxisA = physics3d.Vec3{Y: 1}
		st.PlaneAxisB = physics3d.Vec3{Y: 1}
		st.EnableSwingLimits = true
		st.SwingMin1, st.SwingMax1 = 0, 0 // locked swing1 around +Y
		st.SwingMin2, st.SwingMax2 = -0.3, 0.3
		st.LimitStiffness = 20.0
		st.LimitDamping = 2.0
		w.AddJoint(st)
		// Start with both locked-axis drift (s1=0.25 around +Y) and velocity into soft axis 2 (+Z).
		b.Rot = physics3d.QuatFromAxisAngle(physics3d.Vec3{Y: 1}, 0.25)
		b.AngVel = physics3d.Vec3{Z: 5.0}
		var peakS2 float32
		for range 30 {
			w.Step(dt)
			_, s2 := st.SwingAngles()
			peakS2 = max(peakS2, s2)
		}
		s1End, _ := st.SwingAngles()
		if !(peakS2 > 0.38) {
			t.Fatalf("soft swing cone did not deform past 0.3: peakS2=%v", peakS2)
		}
		if !(math.Abs(float64(s1End)) <= 0.03) {
			t.Fatalf("locked swing axis 1 was not rigidly corrected when LimitStiffness > 0: s1End=%v", s1End)
		}
	})
}

func TestNewJointsSleepWakingAndMotorSleepPrevention(t *testing.T) {
	const dt = time.Second / 60

	// 1. Waking one body in a sleeping pair wakes the partner across Gear, RackAndPinion, Pulley, and Path joints.
	t.Run("IslandWaking", func(t *testing.T) {
		checkWake := func(name string, setup func(*physics3d.World) (a, b *physics3d.Body)) {
			t.Run(name, func(t *testing.T) {
				w := physics3d.NewWorld()
				w.Gravity = physics3d.Vec3{}
				a, b := setup(w)
				for range 45 {
					w.Step(dt)
				}
				if !a.Sleeping || !b.Sleeping {
					t.Fatalf("%s: bodies did not sleep before disturbance (a=%v, b=%v)", name, a.Sleeping, b.Sleeping)
				}
				a.Wake()
				a.AngVel = physics3d.Vec3{Z: 2.0}
				a.Vel = physics3d.Vec3{X: 1.0}
				w.Step(dt)
				if b.Sleeping {
					t.Fatalf("%s: waking body A did not wake sleeping partner B", name)
				}
			})
		}

		checkWake("GearJoint", func(w *physics3d.World) (*physics3d.Body, *physics3d.Body) {
			a := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.3}), physics3d.Vec3{X: -1}, 1.0))
			b := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.3}), physics3d.Vec3{X: 1}, 1.0))
			j, _ := physics3d.NewGearJoint(a, b, physics3d.Vec3{Z: 1}, physics3d.Vec3{Z: 1}, 1.0)
			w.AddJoint(j)
			return a, b
		})
		checkWake("RackAndPinionJoint", func(w *physics3d.World) (*physics3d.Body, *physics3d.Body) {
			a := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.3}), physics3d.Vec3{Y: 1}, 1.0))
			b := w.AddBody(physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.3, Y: 0.2, Z: 0.2}}), physics3d.Vec3{}, 1.0))
			j, _ := physics3d.NewRackAndPinionJoint(a, b, physics3d.Vec3{Z: 1}, physics3d.Vec3{X: 1}, 0.5)
			w.AddJoint(j)
			return a, b
		})
		checkWake("PulleyJoint", func(w *physics3d.World) (*physics3d.Body, *physics3d.Body) {
			a := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.2}), physics3d.Vec3{X: 0, Y: 2}, 1.0))
			b := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.2}), physics3d.Vec3{X: 2, Y: 2}, 1.0))
			j, _ := physics3d.NewPulleyJoint(a, b, physics3d.Vec3{}, physics3d.Vec3{}, physics3d.Vec3{X: 0, Y: 4}, physics3d.Vec3{X: 2, Y: 4}, 1.0, 2.0, 6.0)
			w.AddJoint(j)
			return a, b
		})
		checkWake("PathJoint", func(w *physics3d.World) (*physics3d.Body, *physics3d.Body) {
			a := w.AddBody(physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.3, Y: 0.3, Z: 0.3}}), physics3d.Vec3{}, 1.0))
			b := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.2}), physics3d.Vec3{X: 1}, 1.0))
			j, _ := physics3d.NewPathJoint(a, b, physics3d.Vec3{}, []physics3d.Vec3{{X: 0}, {X: 3}}, false)
			w.AddJoint(j)
			return a, b
		})
	})

	// 2. Active motors on SwingTwistJoint and PathJoint prevent sleeping even when stalled at a limit.
	t.Run("MotorPreventsSleep", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.Gravity = physics3d.Vec3{}

		stBody := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.2}), physics3d.Vec3{}, 1.0))
		st := physics3d.NewSwingTwistJoint(nil, stBody, physics3d.Vec3{}, physics3d.Vec3{}, physics3d.Vec3{X: 1})
		st.EnableTwistLimits = true
		st.MinTwist, st.MaxTwist = 0, 0
		st.MotorTargetVel = physics3d.Vec3{X: 2.0}
		st.MotorMaxTorque = 10.0
		w.AddJoint(st)

		pBody := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.2}), physics3d.Vec3{X: 5}, 1.0))
		pj, err := physics3d.NewPathJoint(nil, pBody, physics3d.Vec3{}, []physics3d.Vec3{{X: 3}, {X: 5}}, false)
		if err != nil {
			t.Fatalf("NewPathJoint: %v", err)
		}
		pj.MotorTargetVel = 2.0
		pj.MotorMaxForce = 10.0
		w.AddJoint(pj)

		// Step well past DefaultTimeToSleep (0.4s = 24 steps).
		for range 60 {
			w.Step(dt)
		}
		if stBody.Sleeping {
			t.Fatal("SwingTwistJoint with active motor fell asleep while stalled against limit")
		}
		if pBody.Sleeping {
			t.Fatal("PathJoint with active motor fell asleep while stalled against endpoint")
		}
	})
}

func TestWorldRestoreRejectsCorruptedJointSnapshotsAndLoadsV5(t *testing.T) {
	const dt = time.Second / 60

	w := physics3d.NewWorld()
	a := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.3}), physics3d.Vec3{X: -1, Y: 2}, 1.0))
	b := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.3}), physics3d.Vec3{X: 1, Y: 2}, 1.0))
	gear, err := physics3d.NewGearJoint(a, b, physics3d.Vec3{Z: 1}, physics3d.Vec3{Z: 1}, 2.0)
	if err != nil {
		t.Fatalf("NewGearJoint: %v", err)
	}
	w.AddJoint(gear)
	w.Step(dt)
	goodSnap := w.Save()
	beforeChecksum := w.Checksum()

	nan32 := float32(math.NaN())
	corruptCases := []struct {
		name   string
		mutate func(*physics3d.WorldSnapshot)
	}{
		{"gear_zero_ratio", func(s *physics3d.WorldSnapshot) { s.Joints[0].Ratio = 0 }},
		{"gear_zero_axis", func(s *physics3d.WorldSnapshot) { s.Joints[0].LocalAxisA = physics3d.Vec3{} }},
		{"gear_nan_angle", func(s *physics3d.WorldSnapshot) { s.Joints[0].AngleA = nan32 }},
		{"rack_zero_ratio", func(s *physics3d.WorldSnapshot) {
			s.Joints[0].Kind = "rackandpinion"
			s.Joints[0].Ratio = nan32
		}},
		{"pulley_min_gt_max", func(s *physics3d.WorldSnapshot) {
			s.Joints[0].Kind = "pulley"
			s.Joints[0].Ratio = 1
			s.Joints[0].MinLength = 5
			s.Joints[0].MaxLength = 2
		}},
		{"path_too_few_points", func(s *physics3d.WorldSnapshot) {
			s.Joints[0].Kind = "path"
			s.Joints[0].PathPoints = []physics3d.Vec3{{X: 0}}
		}},
		{"path_zero_length", func(s *physics3d.WorldSnapshot) {
			s.Joints[0].Kind = "path"
			s.Joints[0].PathPoints = []physics3d.Vec3{{X: 1}, {X: 1}}
		}},
		{"path_bad_rotation_mode", func(s *physics3d.WorldSnapshot) {
			s.Joints[0].Kind = "path"
			s.Joints[0].PathPoints = []physics3d.Vec3{{X: 0}, {X: 2}}
			s.Joints[0].RotationMode = physics3d.PathRotationMode(99)
		}},
		{"path_nan_distance", func(s *physics3d.WorldSnapshot) {
			s.Joints[0].Kind = "path"
			s.Joints[0].PathPoints = []physics3d.Vec3{{X: 0}, {X: 2}}
			s.Joints[0].PathDistance = nan32
		}},
		{"limit_restitution_out_of_range", func(s *physics3d.WorldSnapshot) {
			s.Joints[0].LimitRestitution = 1.5
		}},
		{"limit_stiffness_negative", func(s *physics3d.WorldSnapshot) {
			s.Joints[0].LimitStiffness = -5
		}},
	}

	for _, tc := range corruptCases {
		t.Run(tc.name, func(t *testing.T) {
			bad := goodSnap
			bad.Joints = append([]physics3d.JointSnapshot(nil), goodSnap.Joints...)
			tc.mutate(&bad)
			if err := w.Restore(bad); err == nil {
				t.Fatalf("Restore accepted corrupted snapshot %s", tc.name)
			}
			// World state must remain completely untouched after failed Restore.
			if w.Checksum() != beforeChecksum {
				t.Fatalf("failed Restore mutated world checksum: got %#x, want %#x", w.Checksum(), beforeChecksum)
			}
		})
	}

	// Legacy v5 snapshot (with older joint types and zeroed v6 fields) restores cleanly.
	v5World := physics3d.NewWorld()
	b0 := v5World.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.3}), physics3d.Vec3{Y: 2}, 1.0))
	v5World.AddJoint(physics3d.NewHingeJoint(nil, b0, physics3d.Vec3{Y: 3}, physics3d.Vec3{Y: 1}, physics3d.Vec3{Z: 1}))
	v5World.AddJoint(physics3d.NewSwingTwistJoint(nil, b0, physics3d.Vec3{Y: 3}, physics3d.Vec3{Y: 1}, physics3d.Vec3{Y: -1}))
	v5World.Step(dt)
	v5Snap := v5World.Save()
	v5Snap.Version = 5
	fresh := physics3d.NewWorld()
	if err := fresh.Restore(v5Snap); err != nil {
		t.Fatalf("Restore(v5): %v", err)
	}
	if fresh.Checksum() != v5World.Checksum() {
		t.Fatalf("v5 restored checksum mismatch: %#x != %#x", fresh.Checksum(), v5World.Checksum())
	}
}

// TestPathJointMotorStopsAtOpenEnd drives a rider into the end of an open path; the step that crosses the end starts with the limit slack, so the position solver must pull the overshoot back.
func TestPathJointMotorStopsAtOpenEnd(t *testing.T) {
	const dt = time.Second / 60
	for _, speed := range []float32{6, -6} {
		w := physics3d.NewWorld()
		w.Gravity = physics3d.Vec3{}
		start := physics3d.Vec3{X: 2.5}
		if speed < 0 {
			start = physics3d.Vec3{X: 0.5}
		}
		rider := w.AddBody(physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.2}), start, 1))
		pj, err := physics3d.NewPathJoint(nil, rider, physics3d.Vec3{}, []physics3d.Vec3{{X: 0}, {X: 3}}, false)
		if err != nil {
			t.Fatalf("NewPathJoint: %v", err)
		}
		pj.MotorTargetVel = speed
		pj.MotorMaxForce = 1000
		w.AddJoint(pj)
		wantX := float32(3)
		if speed < 0 {
			wantX = 0
		}
		for i := range 120 {
			w.Step(dt)
			if i >= 30 && !(math.Abs(float64(rider.Pos.X-wantX)) <= 0.005) {
				t.Fatalf("speed=%v step %d: rider at X=%v, Distance=%v, want X within 0.005 of %v", speed, i, rider.Pos.X, pj.Distance(), wantX)
			}
		}
	}
}
