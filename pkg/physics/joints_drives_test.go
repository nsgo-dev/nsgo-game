package physics_test

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo/core"
)

func TestMotorJointDrivesOffsetsWithinCaps(t *testing.T) {
	const dt = time.Second / 60

	var rw physics.RigidWorld
	rw.SolverIterations = 12

	anchor := physics.NewStaticRigidBox(100, 100, 20, 20)
	mover := physics.NewRigidBox(100, 100, 24, 16, 2)
	rw.AddBody(anchor, mover)

	const maxForce = float32(1200)
	const maxTorque = float32(15000)
	mj := physics.NewMotorJoint(anchor, mover, maxForce, maxTorque)
	mj.LinearOffset = core.Point{X: 60, Y: -30}
	mj.AngularOffset = 0.85
	mj.CorrectionFactor = 0.2
	rw.AddJoint(mj)

	for step := range 180 {
		rw.Step(dt)
		fx, fy := mj.ReactionForce()
		fMag := float32(math.Hypot(float64(fx), float64(fy)))
		if fMag > maxForce*1.01 {
			t.Fatalf("step %d: MotorJoint exceeded MaxForce %v: got %v", step, maxForce, fMag)
		}
		tq := float32(math.Abs(float64(mj.ReactionTorque())))
		if tq > maxTorque*1.01 {
			t.Fatalf("step %d: MotorJoint exceeded MaxTorque %v: got %v", step, maxTorque, tq)
		}
	}

	targetWorld := anchor.LocalToWorld(mj.LinearOffset)
	if !near(mover.X, float32(targetWorld.X), 0.5) || !near(mover.Y, float32(targetWorld.Y), 0.5) {
		t.Fatalf("MotorJoint did not reach LinearOffset: pos=(%v,%v) want=(%v,%v)",
			mover.X, mover.Y, targetWorld.X, targetWorld.Y)
	}
	if !near(mover.Angle, mj.AngularOffset, 0.02) {
		t.Fatalf("MotorJoint did not reach AngularOffset: angle=%v want=%v", mover.Angle, mj.AngularOffset)
	}

	// Verify explicit MaxForce/MaxTorque saturation when offset jumps far away.
	mj.MaxForce = 400
	mj.MaxTorque = 1500
	mj.LinearOffset = core.Point{X: 2000, Y: 0}
	mj.AngularOffset = mj.AngularOffset + 2.0
	rw.Step(dt)
	fx, fy := mj.ReactionForce()
	if fMag := float32(math.Hypot(float64(fx), float64(fy))); fMag > 400*1.01 || fMag < 380 {
		t.Fatalf("expected saturated MotorJoint force near 400, got %v", fMag)
	}
	if tq := float32(math.Abs(float64(mj.ReactionTorque()))); tq > 1500*1.01 || tq < 1400 {
		t.Fatalf("expected saturated MotorJoint torque near 1500, got %v", tq)
	}

	// Verify dynamic rotating A: B tracks A.LocalToWorld(LinearOffset) and A.Angle + AngularOffset.
	var rw2 physics.RigidWorld
	rw2.SolverIterations = 12
	bodyA := physics.NewRigidBox(100, 100, 30, 30, 4)
	bodyA.AngularVel = 1.5
	bodyB := physics.NewRigidBox(140, 100, 20, 20, 1)
	rw2.AddBody(bodyA, bodyB)

	mj2 := physics.NewMotorJoint(bodyA, bodyB, 4000, 80000)
	rw2.AddJoint(mj2)
	for range 90 {
		rw2.Step(dt)
	}
	wantPos := bodyA.LocalToWorld(mj2.LinearOffset)
	if dist := float32(math.Hypot(float64(bodyB.X)-float64(wantPos.X), float64(bodyB.Y)-float64(wantPos.Y))); dist > 2.0 {
		t.Fatalf("MotorJoint drifted from rotating bodyA offset: dist=%v", dist)
	}

	// Verify break threshold on MotorJoint.
	var rw3 physics.RigidWorld
	a3 := physics.NewStaticRigidBox(0, 0, 10, 10)
	b3 := physics.NewRigidBox(200, 0, 20, 20, 2)
	rw3.AddBody(a3, b3)
	mj3 := physics.NewMotorJoint(a3, b3, 2000, 2000)
	mj3.LinearOffset = core.Point{X: 0, Y: 0}
	mj3.BreakForce = 500
	rw3.AddJoint(mj3)
	rw3.Step(dt)
	if !mj3.Broken() || len(rw3.JointBreakEvents()) != 1 {
		t.Fatalf("expected MotorJoint to break past BreakForce, broken=%v events=%d", mj3.Broken(), len(rw3.JointBreakEvents()))
	}
}

func TestFrictionJointBringsTopDownBodyToRestAndSleeps(t *testing.T) {
	const dt = time.Second / 60

	var rw physics.RigidWorld
	rw.GravityY = 0
	rw.SolverIterations = 10

	ground := physics.NewStaticRigidBox(0, 0, 20, 20)
	puck := physics.NewRigidBox(100, 100, 24, 24, 2)
	puck.VX = 180
	puck.VY = -90
	puck.AngularVel = 6.0
	rw.AddBody(ground, puck)

	const maxForce = float32(300)
	const maxTorque = float32(1200)
	fj := physics.NewFrictionJoint(ground, puck, core.Point{X: 100, Y: 100}, maxForce, maxTorque)
	rw.AddJoint(fj)

	prevSpeed := math.Hypot(float64(puck.VX), float64(puck.VY))
	prevAng := math.Abs(float64(puck.AngularVel))
	for step := range 180 {
		rw.Step(dt)
		fx, fy := fj.ReactionForce()
		if mag := float32(math.Hypot(float64(fx), float64(fy))); mag > maxForce*1.01 {
			t.Fatalf("step %d: FrictionJoint exceeded MaxForce %v: got %v", step, maxForce, mag)
		}
		if tq := float32(math.Abs(float64(fj.ReactionTorque()))); tq > maxTorque*1.01 {
			t.Fatalf("step %d: FrictionJoint exceeded MaxTorque %v: got %v", step, maxTorque, tq)
		}
		speed := math.Hypot(float64(puck.VX), float64(puck.VY))
		ang := math.Abs(float64(puck.AngularVel))
		if speed > prevSpeed+1e-3 {
			t.Fatalf("step %d: linear speed increased under friction: %v > %v", step, speed, prevSpeed)
		}
		if ang > prevAng+1e-3 {
			t.Fatalf("step %d: angular speed increased under friction: %v > %v", step, ang, prevAng)
		}
		prevSpeed = speed
		prevAng = ang
	}

	if prevSpeed > 0.05 || prevAng > 0.01 {
		t.Fatalf("FrictionJoint did not bring puck to rest: speed=%v angSpeed=%v", prevSpeed, prevAng)
	}
	if !puck.Sleeping() {
		t.Fatalf("expected puck brought to rest by FrictionJoint to fall asleep")
	}

	// Verify FrictionJoint CollideConnected and BreakForce.
	var rw2 physics.RigidWorld
	a := physics.NewStaticRigidBox(100, 100, 30, 30)
	b := physics.NewRigidBox(105, 100, 30, 30, 1) // overlapping a
	b.VX = 200
	rw2.AddBody(a, b)
	fj2 := physics.NewFrictionJoint(a, b, core.Point{X: 105, Y: 100}, 500, 0)
	fj2.BreakForce = 100
	rw2.AddJoint(fj2)
	rw2.Step(dt)
	if !fj2.Broken() {
		t.Fatalf("expected FrictionJoint to break past BreakForce")
	}
}

func TestGearJointAllCombinationsMaintainConstraint(t *testing.T) {
	const dt = time.Second / 60

	t.Run("revolute+revolute", func(t *testing.T) {
		var rw physics.RigidWorld
		rw.SolverIterations = 14

		ground := physics.NewStaticRigidBox(100, 100, 10, 10)
		g1 := physics.NewRigidCircle(80, 100, 18, 2)
		g2 := physics.NewRigidCircle(130, 100, 12, 1)
		rw.AddBody(ground, g1, g2)

		rev1 := physics.NewRevoluteJoint(ground, g1, core.Point{X: 80, Y: 100})
		rev1.EnableMotor = true
		rev1.MotorSpeed = 3.0
		rev1.MaxMotorTorque = 25000
		rev2 := physics.NewRevoluteJoint(ground, g2, core.Point{X: 130, Y: 100})

		const ratio = float32(2.0)
		gear := physics.NewGearJoint(rev1, rev2, ratio)
		rw.AddJoint(rev1, rev2, gear)

		for step := range 120 {
			rw.Step(dt)
			got := rev1.JointAngle() + ratio*rev2.JointAngle()
			if math.Abs(float64(got-gear.Constant)) > 0.02 {
				t.Fatalf("step %d: rev+rev gear constraint violated: c1+r*c2=%v want=%v", step, got, gear.Constant)
			}
		}
		if math.Abs(float64(rev1.JointAngle())) < 1.0 {
			t.Fatalf("gear 1 did not turn enough: angle=%v", rev1.JointAngle())
		}
		if !near(rev2.JointAngle(), -rev1.JointAngle()/ratio, 0.02) {
			t.Fatalf("gear 2 angle=%v want ~%v", rev2.JointAngle(), -rev1.JointAngle()/ratio)
		}
	})

	t.Run("revolute+prismatic", func(t *testing.T) {
		var rw physics.RigidWorld
		rw.SolverIterations = 14

		ground := physics.NewStaticRigidBox(100, 100, 10, 10)
		pinion := physics.NewRigidCircle(100, 100, 20, 2)
		rack := physics.NewRigidBox(100, 150, 40, 12, 1.5)
		rw.AddBody(ground, pinion, rack)

		rev := physics.NewRevoluteJoint(ground, pinion, core.Point{X: 100, Y: 100})
		rev.EnableMotor = true
		rev.MotorSpeed = 2.5
		rev.MaxMotorTorque = 40000
		pris := physics.NewPrismaticJoint(ground, rack, core.Point{X: 100, Y: 150}, core.Point{X: 1, Y: 0})

		// pinionAngle + (-0.05) * rackTranslation == 0 => rackTranslation = 20 * pinionAngle
		const ratio = float32(-0.05)
		gear := physics.NewGearJoint(rev, pris, ratio)
		rw.AddJoint(rev, pris, gear)

		for step := range 120 {
			rw.Step(dt)
			got := rev.JointAngle() + ratio*pris.JointTranslation()
			if math.Abs(float64(got-gear.Constant)) > 0.03 {
				t.Fatalf("step %d: rev+pris gear constraint violated: c1+r*c2=%v want=%v", step, got, gear.Constant)
			}
		}
		if pris.JointTranslation() < 30 {
			t.Fatalf("rack did not translate via pinion: tr=%v", pris.JointTranslation())
		}
	})

	t.Run("prismatic+revolute", func(t *testing.T) {
		var rw physics.RigidWorld
		rw.SolverIterations = 14

		ground := physics.NewStaticRigidBox(100, 100, 10, 10)
		rack := physics.NewRigidBox(100, 150, 40, 12, 1.5)
		pinion := physics.NewRigidCircle(100, 100, 20, 2)
		rw.AddBody(ground, rack, pinion)

		pris := physics.NewPrismaticJoint(ground, rack, core.Point{X: 100, Y: 150}, core.Point{X: 1, Y: 0})
		pris.EnableMotor = true
		pris.MotorSpeed = 40
		pris.MaxMotorForce = 10000
		rev := physics.NewRevoluteJoint(ground, pinion, core.Point{X: 100, Y: 100})

		// rackTranslation + (-20) * pinionAngle == 0
		const ratio = float32(-20.0)
		gear := physics.NewGearJoint(pris, rev, ratio)
		rw.AddJoint(pris, rev, gear)

		for step := range 120 {
			rw.Step(dt)
			got := pris.JointTranslation() + ratio*rev.JointAngle()
			if math.Abs(float64(got-gear.Constant)) > 0.5 {
				t.Fatalf("step %d: pris+rev gear constraint violated: c1+r*c2=%v want=%v", step, got, gear.Constant)
			}
		}
		if rev.JointAngle() < 1.0 {
			t.Fatalf("pinion did not rotate from rack: angle=%v", rev.JointAngle())
		}
	})

	t.Run("prismatic+prismatic", func(t *testing.T) {
		var rw physics.RigidWorld
		rw.SolverIterations = 14

		ground := physics.NewStaticRigidBox(100, 100, 10, 10)
		s1 := physics.NewRigidBox(80, 120, 20, 20, 2)
		s2 := physics.NewRigidBox(160, 120, 20, 20, 2)
		rw.AddBody(ground, s1, s2)

		p1 := physics.NewPrismaticJoint(ground, s1, core.Point{X: 80, Y: 120}, core.Point{X: 0, Y: 1})
		p1.EnableMotor = true
		p1.MotorSpeed = 50
		p1.MaxMotorForce = 12000
		p2 := physics.NewPrismaticJoint(ground, s2, core.Point{X: 160, Y: 120}, core.Point{X: 1, Y: 0})

		const ratio = float32(1.5)
		gear := physics.NewGearJoint(p1, p2, ratio)
		rw.AddJoint(p1, p2, gear)

		for step := range 90 {
			rw.Step(dt)
			got := p1.JointTranslation() + ratio*p2.JointTranslation()
			if math.Abs(float64(got-gear.Constant)) > 0.5 {
				t.Fatalf("step %d: pris+pris gear constraint violated: c1+r*c2=%v want=%v", step, got, gear.Constant)
			}
		}
		if p2.JointTranslation() > -15 {
			t.Fatalf("second slider did not move oppositely: tr2=%v", p2.JointTranslation())
		}
	})

	t.Run("dynamicSharedChassisAndWaking", func(t *testing.T) {
		var rw physics.RigidWorld
		rw.SolverIterations = 14

		chassis := physics.NewRigidBox(100, 100, 80, 20, 10)
		g1 := physics.NewRigidCircle(75, 100, 12, 1)
		g2 := physics.NewRigidCircle(125, 100, 12, 1)
		rw.AddBody(chassis, g1, g2)

		rev1 := physics.NewRevoluteJoint(chassis, g1, core.Point{X: 75, Y: 100})
		rev2 := physics.NewRevoluteJoint(chassis, g2, core.Point{X: 125, Y: 100})
		gear := physics.NewGearJoint(rev1, rev2, 1.0)
		rw.AddJoint(rev1, rev2, gear)

		// Let the whole 3-body assembly fall asleep first.
		for range 60 {
			rw.Step(dt)
		}
		if !chassis.Sleeping() || !g1.Sleeping() || !g2.Sleeping() {
			t.Fatalf("expected resting 3-body gear island to sleep: chassis=%v g1=%v g2=%v",
				chassis.Sleeping(), g1.Sleeping(), g2.Sleeping())
		}

		// Wake only g1 by impulse: GearJoint must wake g2 (and chassis) via the shared island.
		g1.ApplyTorque(180000)
		for range 30 {
			rw.Step(dt)
		}
		if g2.Sleeping() {
			t.Fatalf("expected GearJoint to wake g2 when g1 was disturbed")
		}
		got := rev1.JointAngle() + rev2.JointAngle()
		if math.Abs(float64(got-gear.Constant)) > 0.03 {
			t.Fatalf("shared-chassis gear constraint violated: c1+c2=%v want=%v", got, gear.Constant)
		}
	})
}

func TestGearJointInvalidSubJointsHandledCleanly(t *testing.T) {
	const dt = time.Second / 60

	var rw physics.RigidWorld
	rw.GravityY = 300

	g := physics.NewStaticRigidBox(100, 100, 10, 10)
	s2 := physics.NewStaticRigidBox(150, 100, 10, 10)
	b1 := physics.NewRigidCircle(100, 130, 12, 1)
	b2 := physics.NewRigidCircle(160, 130, 12, 1)
	rw.AddBody(g, s2, b1, b2)

	rev1 := physics.NewRevoluteJoint(g, b1, core.Point{X: 100, Y: 100})
	rev2 := physics.NewRevoluteJoint(g, b2, core.Point{X: 160, Y: 100})
	dist := physics.NewDistanceJoint(g, b1, core.Point{}, core.Point{}, 30)
	staticOnly := physics.NewRevoluteJoint(g, s2, core.Point{X: 125, Y: 100})
	unadded := physics.NewRevoluteJoint(g, b2, core.Point{X: 160, Y: 100})

	gearNil := physics.NewGearJoint(nil, rev2, 1)
	gearSelfSame := physics.NewGearJoint(rev1, rev1, 1)
	gearUnsupported := physics.NewGearJoint(dist, rev2, 1)
	gearStaticOnly := physics.NewGearJoint(staticOnly, rev2, 1)
	gearUnadded := physics.NewGearJoint(rev1, unadded, 1)
	gearNaN := physics.NewGearJoint(rev1, rev2, float32(math.NaN()))
	gearSelfRef := &physics.GearJoint{Ratio: 1}
	gearSelfRef.Joint1 = gearSelfRef
	gearSelfRef.Joint2 = rev2

	rw.AddJoint(rev1, rev2, dist, staticOnly, gearNil, gearSelfSame, gearUnsupported, gearStaticOnly, gearUnadded, gearNaN, gearSelfRef)

	for range 20 {
		rw.Step(dt)
		if math.IsNaN(float64(b1.X)) || math.IsNaN(float64(b2.X)) || math.IsNaN(float64(b1.Angle)) || math.IsNaN(float64(b2.Angle)) {
			t.Fatalf("invalid gear joints produced NaN state")
		}
	}

	// Valid gear joint that later has one sub-joint removed or broken must deactivate cleanly.
	var rw2 physics.RigidWorld
	rw2.SolverIterations = 12
	a := physics.NewStaticRigidBox(100, 100, 10, 10)
	c1 := physics.NewRigidCircle(80, 100, 14, 1)
	c2 := physics.NewRigidCircle(130, 100, 14, 1)
	rw2.AddBody(a, c1, c2)
	r1 := physics.NewRevoluteJoint(a, c1, core.Point{X: 80, Y: 100})
	r1.EnableMotor = true
	r1.MotorSpeed = 3.0
	r1.MaxMotorTorque = 20000
	r2 := physics.NewRevoluteJoint(a, c2, core.Point{X: 130, Y: 100})
	gj := physics.NewGearJoint(r1, r2, 1.0)
	rw2.AddJoint(r1, r2, gj)

	for range 15 {
		rw2.Step(dt)
	}
	rw2.RemoveJoint(r1)
	c2.AngularVel = 0
	angleBefore := c2.Angle
	for range 15 {
		rw2.Step(dt)
	}
	if math.Abs(float64(c2.Angle-angleBefore)) > 1e-4 {
		t.Fatalf("GearJoint stayed active after sub-joint was removed: angleBefore=%v after=%v", angleBefore, c2.Angle)
	}
}

func TestPulleyJointBalancesCounterweightsAndHandlesDegenerateAnchors(t *testing.T) {
	const dt = time.Second / 60

	// Balanced counterweights: lenA + ratio*lenB == constant balances when mB == ratio * mA.
	for _, tc := range []struct {
		name  string
		mA    float32
		mB    float32
		ratio float32
	}{
		{name: "1to1", mA: 2, mB: 2, ratio: 1},
		{name: "ratio2", mA: 1.5, mB: 3.0, ratio: 2},
		{name: "ratioHalf", mA: 3.0, mB: 1.5, ratio: 0.5},
	} {
		t.Run("balanced_"+tc.name, func(t *testing.T) {
			var rw physics.RigidWorld
			rw.GravityY = 500
			rw.SolverIterations = 14

			a := physics.NewRigidBox(100, 150, 20, 20, tc.mA)
			b := physics.NewRigidBox(220, 150, 20, 20, tc.mB)
			rw.AddBody(a, b)

			pj := physics.NewPulleyJoint(
				a, b,
				core.Point{X: 100, Y: 50},
				core.Point{X: 220, Y: 50},
				core.Point{X: 100, Y: 150},
				core.Point{X: 220, Y: 150},
				tc.ratio,
			)
			rw.AddJoint(pj)

			for range 120 {
				rw.Step(dt)
			}
			if !near(a.Y, 150, 0.5) || !near(b.Y, 150, 0.5) {
				t.Fatalf("balanced pulley (%s) drifted: a.Y=%v b.Y=%v want 150", tc.name, a.Y, b.Y)
			}
			if math.Abs(float64(a.VY)) > 0.5 || math.Abs(float64(b.VY)) > 0.5 {
				t.Fatalf("balanced pulley (%s) accelerated: a.VY=%v b.VY=%v", tc.name, a.VY, b.VY)
			}
		})
	}

	// Unbalanced masses: mB > ratio*mA pulls B down and lifts A up while holding lenA + ratio*lenB == Constant.
	t.Run("unbalancedConstraint", func(t *testing.T) {
		var rw physics.RigidWorld
		rw.GravityY = 500
		rw.SolverIterations = 14

		a := physics.NewRigidBox(100, 180, 20, 20, 1.0)
		b := physics.NewRigidBox(220, 120, 20, 20, 4.0)
		rw.AddBody(a, b)

		const ratio = float32(2.0)
		pj := physics.NewPulleyJoint(
			a, b,
			core.Point{X: 100, Y: 40},
			core.Point{X: 220, Y: 40},
			core.Point{X: 100, Y: 180},
			core.Point{X: 220, Y: 120},
			ratio,
		)
		rw.AddJoint(pj)

		for step := range 45 {
			rw.Step(dt)
			sum := pj.CurrentLengthA() + ratio*pj.CurrentLengthB()
			if math.Abs(float64(sum-pj.Constant)) > 0.6 {
				t.Fatalf("step %d: pulley length constraint violated: sum=%v want=%v", step, sum, pj.Constant)
			}
		}
		if a.Y >= 170 || b.Y <= 125 {
			t.Fatalf("expected heavier side B to descend and lift A: a.Y=%v b.Y=%v", a.Y, b.Y)
		}
	})

	// Degenerate zero-length vectors must never produce NaN or panic.
	t.Run("degenerateZeroLength", func(t *testing.T) {
		var rw physics.RigidWorld
		rw.GravityY = 300
		a := physics.NewRigidBox(100, 50, 16, 16, 1)
		b := physics.NewRigidBox(220, 50, 16, 16, 1)
		rw.AddBody(a, b)

		pj := physics.NewPulleyJoint(
			a, b,
			core.Point{X: 100, Y: 50},
			core.Point{X: 220, Y: 50},
			core.Point{X: 100, Y: 50},
			core.Point{X: 220, Y: 50},
			1,
		)
		rw.AddJoint(pj)

		for range 30 {
			rw.Step(dt)
			if math.IsNaN(float64(a.X)) || math.IsNaN(float64(a.Y)) || math.IsNaN(float64(b.X)) || math.IsNaN(float64(b.Y)) {
				t.Fatalf("degenerate PulleyJoint produced NaN")
			}
		}
	})

	// BreakForce on PulleyJoint.
	t.Run("breakable", func(t *testing.T) {
		var rw physics.RigidWorld
		rw.GravityY = 600
		a := physics.NewRigidBox(100, 150, 20, 20, 5)
		b := physics.NewRigidBox(220, 150, 20, 20, 5)
		rw.AddBody(a, b)
		pj := physics.NewPulleyJoint(
			a, b,
			core.Point{X: 100, Y: 50},
			core.Point{X: 220, Y: 50},
			core.Point{X: 100, Y: 150},
			core.Point{X: 220, Y: 150},
			1,
		)
		pj.BreakForce = 1000 // steady tension is m*g = 3000
		rw.AddJoint(pj)
		rw.Step(dt)
		if !pj.Broken() || len(rw.JointBreakEvents()) != 1 {
			t.Fatalf("expected PulleyJoint to break past BreakForce, broken=%v events=%d", pj.Broken(), len(rw.JointBreakEvents()))
		}
	})
}

func TestRevoluteJointPositionDrive(t *testing.T) {
	const dt = time.Second / 60

	t.Run("settlesWithinDriveMax", func(t *testing.T) {
		var rw physics.RigidWorld
		rw.SolverIterations = 12

		hub := physics.NewStaticRigidBox(100, 100, 10, 10)
		arm := physics.NewRigidBox(130, 100, 60, 10, 1)
		rw.AddBody(hub, arm)

		hinge := physics.NewRevoluteJoint(hub, arm, core.Point{X: 100, Y: 100})
		hinge.EnableDrive = true
		hinge.DriveTarget = 1.2
		hinge.DriveStiffness = 30000
		hinge.DriveDamping = 10000 // near-critical damping for I_pivot ≈ 1208
		hinge.DriveMax = 12000
		rw.AddJoint(hinge)

		for step := range 180 {
			rw.Step(dt)
			if tq := float32(math.Abs(float64(hinge.ReactionTorque()))); tq > hinge.DriveMax*1.01 {
				t.Fatalf("step %d: RevoluteJoint drive exceeded DriveMax %v: got %v", step, hinge.DriveMax, tq)
			}
		}
		if !near(hinge.JointAngle(), 1.2, 0.02) {
			t.Fatalf("RevoluteJoint drive did not settle to DriveTarget 1.2: got %v", hinge.JointAngle())
		}
		if math.Abs(float64(hinge.JointSpeed())) > 0.05 {
			t.Fatalf("RevoluteJoint drive did not damp speed: speed=%v", hinge.JointSpeed())
		}
	})

	t.Run("respectsLimitsAndWideUnwrappedRange", func(t *testing.T) {
		var rw physics.RigidWorld
		rw.SolverIterations = 12

		hub := physics.NewStaticRigidBox(100, 100, 10, 10)
		arm := physics.NewRigidBox(130, 100, 60, 10, 1)
		rw.AddBody(hub, arm)

		hinge := physics.NewRevoluteJoint(hub, arm, core.Point{X: 100, Y: 100})
		hinge.EnableLimit = true
		hinge.LowerAngle = -0.5
		hinge.UpperAngle = 0.6
		hinge.EnableDrive = true
		hinge.DriveTarget = 2.0 // beyond UpperAngle
		hinge.DriveStiffness = 40000
		hinge.DriveDamping = 4000
		rw.AddJoint(hinge)

		for step := range 120 {
			rw.Step(dt)
			if ang := hinge.JointAngle(); ang > hinge.UpperAngle+0.02 {
				t.Fatalf("step %d: drive pushed past UpperAngle: angle=%v upper=%v", step, ang, hinge.UpperAngle)
			}
		}
		if !near(hinge.JointAngle(), hinge.UpperAngle, 0.02) {
			t.Fatalf("drive did not hold against UpperAngle: angle=%v upper=%v", hinge.JointAngle(), hinge.UpperAngle)
		}

		// Wide symmetric limits [-2.5, 2.5]: moving from -2.0 to +2.0 must travel through 0 (unwrapped), not wrap into -2.5.
		var rw2 physics.RigidWorld
		rw2.SolverIterations = 12
		hub2 := physics.NewStaticRigidBox(100, 100, 10, 10)
		arm2 := physics.NewRigidBox(100, 100, 40, 10, 1)
		arm2.Angle = -2.0
		rw2.AddBody(hub2, arm2)
		h2 := physics.NewRevoluteJoint(hub2, arm2, core.Point{X: 100, Y: 100})
		h2.ReferenceAngle = 0
		h2.EnableLimit = true
		h2.LowerAngle = -2.5
		h2.UpperAngle = 2.5
		h2.EnableDrive = true
		h2.DriveTarget = 2.0
		h2.DriveStiffness = 8000
		h2.DriveDamping = 1200
		rw2.AddJoint(h2)

		for range 180 {
			rw2.Step(dt)
		}
		if !near(h2.JointAngle(), 2.0, 0.05) {
			t.Fatalf("limited wide-range drive did not reach +2.0: got %v", h2.JointAngle())
		}
	})

	t.Run("shortestPathAngleWrapWhenUnlimited", func(t *testing.T) {
		var rw physics.RigidWorld
		rw.SolverIterations = 12

		hub := physics.NewStaticRigidBox(100, 100, 10, 10)
		arm := physics.NewRigidBox(100, 100, 40, 10, 1)
		arm.Angle = 0.1
		rw.AddBody(hub, arm)

		hinge := physics.NewRevoluteJoint(hub, arm, core.Point{X: 100, Y: 100})
		hinge.ReferenceAngle = 0
		hinge.EnableDrive = true
		hinge.DriveTarget = float32(2*math.Pi - 0.2) // shortest path from 0.1 is -0.3 rad to -0.2 rad
		hinge.DriveStiffness = 10000
		hinge.DriveDamping = 1200
		rw.AddJoint(hinge)

		for range 120 {
			rw.Step(dt)
		}
		if !near(hinge.JointAngle(), -0.2, 0.03) {
			t.Fatalf("unlimited RevoluteJoint did not take shortest angular path to -0.2: got %v", hinge.JointAngle())
		}
	})

	t.Run("disabledDriveMatchesZeroValue", func(t *testing.T) {
		run := func(setUnusedDriveFields bool) uint64 {
			var rw physics.RigidWorld
			rw.GravityY = 500
			hub := physics.NewStaticRigidBox(100, 100, 10, 10)
			arm := physics.NewRigidBox(130, 100, 60, 10, 1)
			rw.AddBody(hub, arm)
			h := physics.NewRevoluteJoint(hub, arm, core.Point{X: 100, Y: 100})
			if setUnusedDriveFields {
				h.EnableDrive = false
				h.DriveTarget = 1.5
				h.DriveStiffness = 50000
				h.DriveDamping = 5000
				h.DriveMax = 10000
			}
			rw.AddJoint(h)
			for range 60 {
				rw.Step(dt)
			}
			// Compare poses bit-for-bit (Checksum differs only because unused fields are non-zero).
			return uint64(math.Float32bits(arm.X))<<32 | uint64(math.Float32bits(arm.Angle))
		}
		if got, want := run(true), run(false); got != want {
			t.Fatalf("EnableDrive=false changed simulation: %#x != %#x", got, want)
		}
	})
}

func TestPrismaticJointPositionDrive(t *testing.T) {
	const dt = time.Second / 60

	t.Run("settlesWithinDriveMaxAndRespectsLimits", func(t *testing.T) {
		var rw physics.RigidWorld
		rw.SolverIterations = 12

		rail := physics.NewStaticRigidBox(100, 100, 20, 20)
		carriage := physics.NewRigidBox(100, 100, 24, 16, 2)
		rw.AddBody(rail, carriage)

		slider := physics.NewPrismaticJoint(rail, carriage, core.Point{X: 100, Y: 100}, core.Point{X: 3, Y: 4})
		slider.EnableDrive = true
		slider.DriveTarget = 45
		slider.DriveStiffness = 300
		slider.DriveDamping = 45
		slider.DriveMax = 500
		rw.AddJoint(slider)

		for step := range 180 {
			rw.Step(dt)
			fx, fy := slider.ReactionForce()
			// Project reaction force onto slide axis (3/5, 4/5) to inspect drive force cap.
			fAxis := float32(math.Abs(float64(fx)*0.6 + float64(fy)*0.8))
			if fAxis > slider.DriveMax*1.02 {
				t.Fatalf("step %d: PrismaticJoint drive exceeded DriveMax %v: got %v", step, slider.DriveMax, fAxis)
			}
		}
		if !near(slider.JointTranslation(), 45, 0.4) {
			t.Fatalf("PrismaticJoint drive did not settle to DriveTarget 45: got %v", slider.JointTranslation())
		}

		// Enable limits and target beyond UpperTranslation: must stop at UpperTranslation.
		slider.EnableLimit = true
		slider.LowerTranslation = -10
		slider.UpperTranslation = 60
		slider.DriveTarget = 120
		for step := range 120 {
			rw.Step(dt)
			if tr := slider.JointTranslation(); tr > slider.UpperTranslation+0.5 {
				t.Fatalf("step %d: PrismaticJoint drive pushed past UpperTranslation: tr=%v upper=%v",
					step, tr, slider.UpperTranslation)
			}
		}
		if !near(slider.JointTranslation(), 60, 0.5) {
			t.Fatalf("PrismaticJoint drive did not hold at UpperTranslation 60: got %v", slider.JointTranslation())
		}
	})

	t.Run("disabledDriveMatchesZeroValue", func(t *testing.T) {
		run := func(setUnusedDriveFields bool) uint64 {
			var rw physics.RigidWorld
			rw.GravityY = 400
			rail := physics.NewStaticRigidBox(100, 100, 20, 20)
			carriage := physics.NewRigidBox(100, 100, 24, 16, 2)
			rw.AddBody(rail, carriage)
			s := physics.NewPrismaticJoint(rail, carriage, core.Point{X: 100, Y: 100}, core.Point{X: 0, Y: 1})
			if setUnusedDriveFields {
				s.EnableDrive = false
				s.DriveTarget = -50
				s.DriveStiffness = 500
				s.DriveDamping = 50
				s.DriveMax = 1000
			}
			rw.AddJoint(s)
			for range 60 {
				rw.Step(dt)
			}
			return uint64(math.Float32bits(carriage.Y))<<32 | uint64(math.Float32bits(carriage.VY))
		}
		if got, want := run(true), run(false); got != want {
			t.Fatalf("EnableDrive=false changed PrismaticJoint simulation: %#x != %#x", got, want)
		}
	})
}

func buildNewJointsMultiIslandWorld(workers int) (*physics.RigidWorld, *physics.GearJoint, *physics.MotorJoint) {
	rw := &physics.RigidWorld{
		GravityY:         360,
		SolverIterations: 12,
		Workers:          workers,
	}

	// Island 1: MotorJoint + FrictionJoint pair.
	mBase := physics.NewStaticRigidBox(80, 100, 12, 12)
	mBase.ID = 1
	mBody := physics.NewRigidBox(100, 110, 20, 20, 1.5)
	mBody.ID = 2
	fGround := physics.NewStaticRigidBox(180, 100, 12, 12)
	fGround.ID = 3
	fPuck := physics.NewRigidBox(180, 100, 22, 22, 1.2)
	fPuck.ID = 4
	fPuck.VX = 140
	fPuck.AngularVel = 4.0

	// Island 2: GearJoint coupling two RevoluteJoints (GearJoint inserted BEFORE sub-joints to test order-independent Restore!).
	gAnchor := physics.NewStaticRigidBox(300, 100, 12, 12)
	gAnchor.ID = 5
	gear1 := physics.NewRigidCircle(280, 100, 16, 2)
	gear1.ID = 6
	gear2 := physics.NewRigidCircle(330, 100, 12, 1)
	gear2.ID = 7

	// Island 3: GearJoint coupling RevoluteJoint + PrismaticJoint (with position drive on the revolute).
	rpAnchor := physics.NewStaticRigidBox(460, 100, 12, 12)
	rpAnchor.ID = 8
	rpPinion := physics.NewRigidCircle(460, 100, 16, 1.5)
	rpPinion.ID = 9
	rpRack := physics.NewRigidBox(460, 150, 36, 12, 1.0)
	rpRack.ID = 10

	// Island 4: PulleyJoint counterweights.
	pA := physics.NewRigidBox(600, 150, 20, 20, 1.2)
	pA.ID = 11
	pB := physics.NewRigidBox(700, 150, 20, 20, 3.0)
	pB.ID = 12

	// Island 5: Driven PrismaticJoint with limits.
	prRail := physics.NewStaticRigidBox(820, 100, 12, 12)
	prRail.ID = 13
	prCar := physics.NewRigidBox(820, 100, 22, 16, 1.5)
	prCar.ID = 14

	// Island 6: Breakable GearJoint (breaks at step 35 when torque spikes).
	bgAnchor := physics.NewStaticRigidBox(940, 100, 12, 12)
	bgAnchor.ID = 15
	bg1 := physics.NewRigidCircle(920, 100, 14, 1)
	bg1.ID = 16
	bg2 := physics.NewRigidCircle(960, 100, 14, 1)
	bg2.ID = 17

	rw.AddBody(
		mBase, mBody, fGround, fPuck,
		gAnchor, gear1, gear2,
		rpAnchor, rpPinion, rpRack,
		pA, pB,
		prRail, prCar,
		bgAnchor, bg1, bg2,
	)

	mj := physics.NewMotorJoint(mBase, mBody, 900, 12000)
	mj.LinearOffset = core.Point{X: 35, Y: -20}
	mj.AngularOffset = 0.6

	fj := physics.NewFrictionJoint(fGround, fPuck, core.Point{X: 180, Y: 100}, 280, 900)

	rev1 := physics.NewRevoluteJoint(gAnchor, gear1, core.Point{X: 280, Y: 100})
	rev1.EnableMotor = true
	rev1.MotorSpeed = 2.5
	rev1.MaxMotorTorque = 20000
	rev2 := physics.NewRevoluteJoint(gAnchor, gear2, core.Point{X: 330, Y: 100})
	gearRR := physics.NewGearJoint(rev1, rev2, 1.5)

	rpRev := physics.NewRevoluteJoint(rpAnchor, rpPinion, core.Point{X: 460, Y: 100})
	rpRev.EnableDrive = true
	rpRev.DriveTarget = 1.4
	rpRev.DriveStiffness = 20000
	rpRev.DriveDamping = 2500
	rpRev.DriveMax = 15000
	rpPris := physics.NewPrismaticJoint(rpAnchor, rpRack, core.Point{X: 460, Y: 150}, core.Point{X: 1, Y: 0})
	gearRP := physics.NewGearJoint(rpRev, rpPris, -0.05)

	pulley := physics.NewPulleyJoint(
		pA, pB,
		core.Point{X: 600, Y: 40},
		core.Point{X: 700, Y: 40},
		core.Point{X: 600, Y: 150},
		core.Point{X: 700, Y: 150},
		2.0,
	)

	prSlider := physics.NewPrismaticJoint(prRail, prCar, core.Point{X: 820, Y: 100}, core.Point{X: 1, Y: 0.5})
	prSlider.EnableLimit = true
	prSlider.LowerTranslation = -20
	prSlider.UpperTranslation = 50
	prSlider.EnableDrive = true
	prSlider.DriveTarget = 35
	prSlider.DriveStiffness = 250
	prSlider.DriveDamping = 35
	prSlider.DriveMax = 800

	bRev1 := physics.NewRevoluteJoint(bgAnchor, bg1, core.Point{X: 920, Y: 100})
	bRev2 := physics.NewRevoluteJoint(bgAnchor, bg2, core.Point{X: 960, Y: 100})
	bGear := physics.NewGearJoint(bRev1, bRev2, 1.0)
	bGear.BreakTorque = 4000

	// Deliberately add gearRR BEFORE rev1 and rev2 to verify order-independent snapshot Restore.
	rw.AddJoint(mj, fj, gearRR, rev1, rev2, rpRev, rpPris, gearRP, pulley, prSlider, bRev1, bRev2, bGear)
	return rw, gearRR, mj
}

func TestNewJointsAndDrivesParallelBitIdenticalAndSnapshotRestore(t *testing.T) {
	const dt = time.Second / 60

	stepAt := func(rw *physics.RigidWorld, step int) {
		if step == 35 {
			// Spike torque on bg1 (index 15) to break bGear.
			rw.Bodies[15].ApplyTorque(600000)
		}
		rw.Step(dt)
	}

	// 1. Workers=1 vs Workers=4 bit-identical across all new joints and gear-coupled islands.
	seq, _, _ := buildNewJointsMultiIslandWorld(1)
	par, _, _ := buildNewJointsMultiIslandWorld(4)
	for step := range 90 {
		stepAt(seq, step)
		stepAt(par, step)
	}
	assertRigidWorldsBitIdentical(t, "new joints 1 vs 4 workers", par, seq)

	// 2. Save right after break event at step 35, JSON round-trip, restore in-place and fresh, and re-step.
	rw, origGear, origMotor := buildNewJointsMultiIslandWorld(1)
	for step := 0; step <= 35; step++ {
		stepAt(rw, step)
	}
	if len(rw.JointBreakEvents()) != 1 {
		t.Fatalf("expected 1 break event for bGear at step 35, got %d", len(rw.JointBreakEvents()))
	}

	snap := rw.Save()
	if snap.Version != physics.SnapshotVersion {
		t.Fatalf("snapshot version = %d, want %d", snap.Version, physics.SnapshotVersion)
	}
	snapHash := rw.Checksum()
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	var decoded physics.RigidWorldSnapshot
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}

	for step := 36; step < 90; step++ {
		stepAt(rw, step)
	}
	wantHash := rw.Checksum()
	if wantHash != seq.Checksum() {
		t.Fatalf("reference hash mismatch: %#016x != %#016x", wantHash, seq.Checksum())
	}

	// In-place restore preserves MotorJoint and GearJoint pointers and sub-joint bindings.
	if err := rw.Restore(decoded); err != nil {
		t.Fatalf("in-place Restore: %v", err)
	}
	if rw.Checksum() != snapHash {
		t.Fatalf("restored checksum = %#016x, want %#016x", rw.Checksum(), snapHash)
	}
	if rw.Joints[0] != origMotor {
		t.Fatalf("MotorJoint pointer was not preserved across in-place Restore")
	}
	if rw.Joints[2] != origGear {
		t.Fatalf("GearJoint pointer was not preserved across in-place Restore")
	}
	if origGear.Joint1 != rw.Joints[3] || origGear.Joint2 != rw.Joints[4] {
		t.Fatalf("GearJoint sub-joint pointers not preserved across Restore")
	}
	for step := 36; step < 90; step++ {
		stepAt(rw, step)
	}
	if rw.Checksum() != wantHash {
		t.Fatalf("in-place continuation checksum = %#016x, want %#016x", rw.Checksum(), wantHash)
	}

	// Fresh world restore produces bit-identical continuation (also with Workers=4).
	fresh := &physics.RigidWorld{Workers: 4}
	if err := fresh.Restore(decoded); err != nil {
		t.Fatalf("fresh Restore: %v", err)
	}
	if fresh.Checksum() != snapHash {
		t.Fatalf("fresh restored checksum = %#016x, want %#016x", fresh.Checksum(), snapHash)
	}
	for step := 36; step < 90; step++ {
		stepAt(fresh, step)
	}
	if fresh.Checksum() != wantHash {
		t.Fatalf("fresh parallel continuation checksum = %#016x, want %#016x", fresh.Checksum(), wantHash)
	}
}

func TestSnapshotValidationNewJointsAndOldVersions(t *testing.T) {
	rw := &physics.RigidWorld{}

	// Old versions 1..5 must still restore cleanly.
	for _, oldVer := range []int{1, 2, 3, 4, 5} {
		if err := rw.Restore(physics.RigidWorldSnapshot{Version: oldVer}); err != nil {
			t.Fatalf("restoring version %d RigidWorldSnapshot failed: %v", oldVer, err)
		}
	}

	cases := []struct {
		name string
		snap physics.RigidWorldSnapshot
	}{
		{
			name: "gearOutOfRangeJoint1",
			snap: physics.RigidWorldSnapshot{
				Version: physics.SnapshotVersion,
				Joints: []physics.RigidJointSnapshot{
					{Kind: "gear", BodyAIndex: -1, BodyBIndex: -1, Joint1Index: 5, Joint2Index: -1, Ratio: 1},
				},
			},
		},
		{
			name: "gearSelfReferential",
			snap: physics.RigidWorldSnapshot{
				Version: physics.SnapshotVersion,
				Joints: []physics.RigidJointSnapshot{
					{Kind: "gear", BodyAIndex: -1, BodyBIndex: -1, Joint1Index: 0, Joint2Index: -1, Ratio: 1},
				},
			},
		},
		{
			name: "gearBothIndexAndDetached",
			snap: physics.RigidWorldSnapshot{
				Version: physics.SnapshotVersion,
				Joints: []physics.RigidJointSnapshot{
					{Kind: "revolute", BodyAIndex: -1, BodyBIndex: -1},
					{
						Kind:           "gear",
						BodyAIndex:     -1,
						BodyBIndex:     -1,
						Joint1Index:    0,
						Joint2Index:    -1,
						DetachedJoint1: &physics.RigidJointSnapshot{Kind: "revolute", BodyAIndex: -1, BodyBIndex: -1},
						Ratio:          1,
					},
				},
			},
		},
		{
			name: "gearNestedInDetached",
			snap: physics.RigidWorldSnapshot{
				Version: physics.SnapshotVersion,
				Joints: []physics.RigidJointSnapshot{
					{
						Kind:           "gear",
						BodyAIndex:     -1,
						BodyBIndex:     -1,
						Joint1Index:    -1,
						Joint2Index:    -1,
						DetachedJoint1: &physics.RigidJointSnapshot{Kind: "gear", BodyAIndex: -1, BodyBIndex: -1, Joint1Index: -1, Joint2Index: -1},
						Ratio:          1,
					},
				},
			},
		},
		{
			name: "nonGearWithDetachedSubJoint",
			snap: physics.RigidWorldSnapshot{
				Version: physics.SnapshotVersion,
				Joints: []physics.RigidJointSnapshot{
					{
						Kind:           "revolute",
						BodyAIndex:     -1,
						BodyBIndex:     -1,
						DetachedJoint1: &physics.RigidJointSnapshot{Kind: "revolute", BodyAIndex: -1, BodyBIndex: -1},
					},
				},
			},
		},
		{
			name: "pulleyNegativeRatio",
			snap: physics.RigidWorldSnapshot{
				Version: physics.SnapshotVersion,
				Joints: []physics.RigidJointSnapshot{
					{Kind: "pulley", BodyAIndex: -1, BodyBIndex: -1, Ratio: -1},
				},
			},
		},
		{
			name: "revoluteNegativeDriveStiffness",
			snap: physics.RigidWorldSnapshot{
				Version: physics.SnapshotVersion,
				Joints: []physics.RigidJointSnapshot{
					{Kind: "revolute", BodyAIndex: -1, BodyBIndex: -1, EnableDrive: true, DriveStiffness: -10},
				},
			},
		},
		{
			name: "prismaticNegativeDriveDamping",
			snap: physics.RigidWorldSnapshot{
				Version: physics.SnapshotVersion,
				Joints: []physics.RigidJointSnapshot{
					{Kind: "prismatic", BodyAIndex: -1, BodyBIndex: -1, EnableDrive: true, DriveDamping: -5},
				},
			},
		},
		{
			name: "gearNonFiniteRatio",
			snap: physics.RigidWorldSnapshot{
				Version: physics.SnapshotVersion,
				Joints: []physics.RigidJointSnapshot{
					{Kind: "gear", BodyAIndex: -1, BodyBIndex: -1, Joint1Index: -1, Joint2Index: -1, Ratio: float32(math.Inf(1))},
				},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := rw.Restore(tc.snap); err == nil {
				t.Fatalf("expected Restore error for %s, got nil", tc.name)
			}
		})
	}
}
