package physics

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

func TestRigidBodyLockRotation(t *testing.T) {
	const dt = time.Second / 60

	t.Run("zeroes_angular_response_and_preserves_angle", func(t *testing.T) {
		w := &RigidWorld{GravityY: 600, DisableSleep: true}
		ledge := NewStaticRigidBox(120, 120, 40, 20)
		box := NewRigidBox(100, 80, 30, 30, 2)
		box.Angle = 0.35
		box.LockRotation = true
		w.AddBody(ledge, box)

		// Apply off-center impulse and direct torque before stepping.
		box.ApplyTorque(5000)
		box.ApplyImpulseAtPoint(120, -40, core.Point{X: 115, Y: 65})
		// Step: prepareMass must clear InvInertia, AngularVel, and torque.
		for range 45 {
			box.ApplyTorque(2000)
			w.Step(dt)
			if box.InvInertia != 0 {
				t.Fatalf("InvInertia = %v, want 0 while LockRotation is true", box.InvInertia)
			}
			if box.AngularVel != 0 {
				t.Fatalf("AngularVel = %v, want 0 while LockRotation is true", box.AngularVel)
			}
			if box.Angle != 0.35 {
				t.Fatalf("Angle = %v, want preserved 0.35", box.Angle)
			}
		}

		// Off-center impulse after prepareMass must also impart zero spin.
		box.ApplyImpulseAtPoint(80, 60, core.Point{X: core.Points(box.X + 15), Y: core.Points(box.Y - 15)})
		if box.AngularVel != 0 {
			t.Fatalf("AngularVel after ApplyImpulseAtPoint = %v, want 0", box.AngularVel)
		}

		// Explicit Angle mutation is respected.
		box.Angle = -0.5
		w.Step(dt)
		if box.Angle != -0.5 || box.AngularVel != 0 {
			t.Fatalf("explicit angle not preserved: Angle=%v AngularVel=%v", box.Angle, box.AngularVel)
		}
	})

	t.Run("joints_and_ccd_do_not_rotate_locked_body", func(t *testing.T) {
		w := &RigidWorld{GravityY: 600, DisableSleep: true}
		anchor := NewStaticRigidBox(100, 40, 10, 10)
		pend := NewRigidBox(140, 40, 20, 20, 2)
		pend.LockRotation = true
		wall := NewStaticRigidBox(220, 100, 12, 200)
		bullet := NewRigidBox(160, 100, 16, 16, 1)
		bullet.Bullet = true
		bullet.LockRotation = true
		bullet.Angle = 0.25
		bullet.VX = 4000
		w.AddBody(anchor, pend, wall, bullet)
		w.AddJoint(NewDistanceJoint(anchor, pend, core.Point{X: 0, Y: 0}, core.Point{X: -8, Y: -8}, 0))

		for range 30 {
			w.Step(dt)
			if pend.AngularVel != 0 || pend.Angle != 0 {
				t.Fatalf("joint rotated locked body: Angle=%v AngularVel=%v", pend.Angle, pend.AngularVel)
			}
			if bullet.AngularVel != 0 || bullet.Angle != 0.25 {
				t.Fatalf("CCD rotated locked bullet: Angle=%v AngularVel=%v", bullet.Angle, bullet.AngularVel)
			}
		}
	})

	t.Run("clearing_lock_recomputes_inertia_and_resumes_rotation", func(t *testing.T) {
		w := &RigidWorld{GravityY: 0, DisableSleep: true}
		// Start as struct literal with LockRotation: true and zero Inertia.
		box := &RigidBody{
			Shape:        BoxShape(Box{X: 90, Y: 90, W: 20, H: 20}),
			X:            100,
			Y:            100,
			Mass:         3,
			LockRotation: true,
		}
		w.AddBody(box)
		w.Step(dt)
		if box.InvInertia != 0 {
			t.Fatalf("InvInertia = %v, want 0 while locked", box.InvInertia)
		}

		// Unlock rotation and step; inertia must be derived cleanly.
		box.LockRotation = false
		w.Step(dt)
		wantInertia := float32(3.0 * (20.0*20.0 + 20.0*20.0) / 12.0)
		if !(math.Abs(float64(box.Inertia-wantInertia)) <= 1e-3) || !(box.InvInertia > 0) {
			t.Fatalf("after unlock Inertia=%v InvInertia=%v, want Inertia~%v", box.Inertia, box.InvInertia, wantInertia)
		}

		box.ApplyImpulseAtPoint(0, 60, core.Point{X: 110, Y: 100})
		w.Step(dt)
		if box.AngularVel == 0 || box.Angle == 0 {
			t.Fatalf("unlocked body did not rotate: Angle=%v AngularVel=%v", box.Angle, box.AngularVel)
		}
	})
}

func TestRigidBodyAllowSleep(t *testing.T) {
	const dt = time.Second / 60

	t.Run("zero_literal_defaults_to_allow_sleep", func(t *testing.T) {
		lit := &RigidBody{
			Shape: BoxShape(Box{X: 90, Y: 70, W: 20, H: 20}),
			X:     100,
			Y:     80,
			Mass:  1,
		}
		if !lit.EffectiveAllowSleep() {
			t.Fatal("zero-initialized RigidBody should default to EffectiveAllowSleep() == true")
		}
		ctor := NewRigidBox(100, 80, 20, 20, 1)
		if !ctor.AllowSleep || !ctor.EffectiveAllowSleep() {
			t.Fatal("NewRigidBox should initialize AllowSleep == true")
		}

		w := &RigidWorld{GravityY: 600}
		floor := NewStaticRigidBox(100, 110, 200, 20)
		w.AddBody(floor, lit)
		if !lit.AllowSleep {
			t.Fatal("AddBody should materialize AllowSleep == true for unset literal")
		}
		for range 180 {
			w.Step(dt)
		}
		if !lit.Sleeping() {
			t.Fatal("zero-initialized RigidBody resting on floor did not sleep")
		}
	})

	t.Run("disabling_sleep_wakes_and_keeps_island_awake_while_other_sleeps", func(t *testing.T) {
		w := &RigidWorld{GravityY: 600}
		floorA := NewStaticRigidBox(100, 110, 160, 20)
		baseA := NewRigidBox(100, 90, 20, 20, 1)
		topA := NewRigidBox(100, 70, 20, 20, 1)

		floorB := NewStaticRigidBox(400, 110, 160, 20)
		boxB := NewRigidBox(400, 90, 20, 20, 1)

		w.AddBody(floorA, baseA, topA, floorB, boxB)

		// Let both islands fall asleep first.
		for range 180 {
			w.Step(dt)
		}
		if !baseA.Sleeping() || !topA.Sleeping() || !boxB.Sleeping() {
			t.Fatalf("expected all resting bodies asleep: baseA=%v topA=%v boxB=%v", baseA.Sleeping(), topA.Sleeping(), boxB.Sleeping())
		}

		// Disable sleep on baseA: must wake immediately and keep island A awake while island B stays asleep.
		baseA.SetAllowSleep(false)
		if baseA.Sleeping() {
			t.Fatal("SetAllowSleep(false) did not wake body immediately")
		}
		if baseA.EffectiveAllowSleep() {
			t.Fatal("EffectiveAllowSleep() = true after SetAllowSleep(false)")
		}
		for range 180 {
			w.Step(dt)
		}
		if baseA.Sleeping() || topA.Sleeping() {
			t.Fatalf("island A should stay awake: baseA=%v topA=%v", baseA.Sleeping(), topA.Sleeping())
		}
		if !boxB.Sleeping() {
			t.Fatal("independent island B should remain asleep")
		}

		// Re-enabling sleep allows island A to settle back to sleep.
		baseA.SetAllowSleep(true)
		for range 180 {
			w.Step(dt)
		}
		if !baseA.Sleeping() || !topA.Sleeping() {
			t.Fatalf("island A did not sleep after SetAllowSleep(true): baseA=%v topA=%v", baseA.Sleeping(), topA.Sleeping())
		}
	})
}

func TestRigidBodyCustomCenterOfMass(t *testing.T) {
	const dt = time.Second / 60

	t.Run("parallel_axis_inertia_and_ensureLocal_preservation", func(t *testing.T) {
		// Box: I_centroid = m*(w^2 + h^2)/12, shifted by (10, -5).
		box := NewRigidBox(100, 100, 40, 20, 4)
		iBoxBase := float64(box.Inertia)
		box.SetCenterOfMass(core.Point{X: 10, Y: -5})
		wantBoxI := iBoxBase + 4.0*(10*10+5*5)
		if !(math.Abs(float64(box.Inertia)-wantBoxI) <= 1e-2) {
			t.Fatalf("box Inertia = %v, want %v", box.Inertia, wantBoxI)
		}
		if got := box.WorldCenterOfMass(); got.X != 110 || got.Y != 95 {
			t.Fatalf("box WorldCenterOfMass = %+v, want (110, 95)", got)
		}

		// ClearCenterOfMass restores base inertia.
		box.ClearCenterOfMass()
		if !(math.Abs(float64(box.Inertia)-iBoxBase) <= 1e-2) || box.CenterOfMass != (core.Point{}) {
			t.Fatalf("ClearCenterOfMass got Inertia=%v COM=%+v, want %v (0,0)", box.Inertia, box.CenterOfMass, iBoxBase)
		}

		// Polygon struct literal: ensureLocal must NOT overwrite (X, Y) when SetCenterOfMass is used.
		poly := NewBoxPolygon(60, 50, 20, 10, 0)
		pBody := &RigidBody{
			Shape: PolygonShape(poly),
			X:     50,
			Y:     50,
			Mass:  3,
		}
		pBody.SetCenterOfMass(core.Point{X: 0, Y: 0}) // Explicitly pin COM to (50, 50), 10px away from polygon centroid (60, 50).
		if pBody.X != 50 || pBody.Y != 50 {
			t.Fatalf("ensureLocal overwrote pose to (%v, %v), want (50, 50)", pBody.X, pBody.Y)
		}
		iPolyBase := float64(PolygonShape(poly).MomentOfInertia(3))
		wantPolyI := iPolyBase + 3.0*(10*10)
		if !(math.Abs(float64(pBody.Inertia)-wantPolyI) <= 1e-1) {
			t.Fatalf("polygon Inertia = %v, want %v", pBody.Inertia, wantPolyI)
		}

		// Compound shape: parallel-axis shift from compound centroid.
		comp := CompoundShape(
			CompoundChild{Shape: BoxShape(Box{X: -10, Y: -5, W: 20, H: 10}), OffsetX: -10},
			CompoundChild{Shape: BoxShape(Box{X: -10, Y: -5, W: 20, H: 10}), OffsetX: 10},
		)
		cBody := NewRigidBody(comp, 6)
		iCompBase := float64(cBody.Inertia)
		cBody.SetCenterOfMass(core.Point{X: 12, Y: 0})
		wantCompI := iCompBase + 6.0*(12*12)
		if !(math.Abs(float64(cBody.Inertia)-wantCompI) <= 1e-1) {
			t.Fatalf("compound Inertia = %v, want %v", cBody.Inertia, wantCompI)
		}
	})

	t.Run("rotates_around_world_com_and_impulse_lever_arm", func(t *testing.T) {
		w := &RigidWorld{GravityY: 0, DisableSleep: true}
		b := NewRigidBox(100, 100, 40, 10, 2)
		b.SetCenterOfMass(core.Point{X: 15, Y: 0})
		w.AddBody(b)

		// Impulse at WorldCenterOfMass imparts linear velocity with zero angular velocity.
		com0 := b.WorldCenterOfMass()
		b.ApplyImpulseAtPoint(0, 40, com0)
		if b.AngularVel != 0 {
			t.Fatalf("impulse at COM gave AngularVel=%v, want 0", b.AngularVel)
		}
		b.VX, b.VY = 0, 0

		// Impulse at geometric origin (100, 100) has r = (-15, 0) from COM (115, 100), so +Y impulse gives negative torque.
		b.ApplyImpulseAtPoint(0, 40, core.Point{X: 100, Y: 100})
		if !(b.AngularVel < 0) {
			t.Fatalf("impulse at geometric center gave AngularVel=%v, want < 0", b.AngularVel)
		}

		// Free spin in zero-G keeps WorldCenterOfMass fixed while (b.X, b.Y) orbits it.
		b.VX, b.VY, b.AngularVel = 0, 0, 4.0
		comStart := b.WorldCenterOfMass()
		for range 60 {
			w.Step(dt)
		}
		comEnd := b.WorldCenterOfMass()
		if !(math.Hypot(float64(comEnd.X-comStart.X), float64(comEnd.Y-comStart.Y)) <= 1e-3) {
			t.Fatalf("WorldCenterOfMass drifted during free spin: start=%+v end=%+v", comStart, comEnd)
		}
		if !(math.Hypot(float64(b.X-100), float64(b.Y-100)) >= 1.0) {
			t.Fatalf("geometric center (X, Y) did not orbit around WorldCenterOfMass: (%v, %v)", b.X, b.Y)
		}
	})

	t.Run("off_center_pendulum_swings_under_gravity", func(t *testing.T) {
		w := &RigidWorld{GravityY: 600, DisableSleep: true}
		pivot := NewStaticRigidBox(100, 50, 8, 8)
		bar := NewRigidBox(100, 50, 40, 10, 2)
		// Put COM to the right of the revolute pivot at (100, 50); gravity (+Y) must swing it clockwise (+Angle).
		bar.SetCenterOfMass(core.Point{X: 16, Y: 0})
		w.AddBody(pivot, bar)
		w.AddJoint(NewRevoluteJoint(pivot, bar, core.Point{X: 100, Y: 50}))

		for range 20 {
			w.Step(dt)
		}
		if !(bar.Angle > 0.05) {
			t.Fatalf("off-center COM bar did not swing under gravity: Angle=%v", bar.Angle)
		}
	})
}

func TestRigidBodyOneWayCollision(t *testing.T) {
	const dt = time.Second / 60

	t.Run("static_horizontal_platform_front_and_behind_with_apex_inside", func(t *testing.T) {
		// 1. Falling from above lands and holds stably.
		w := &RigidWorld{GravityY: 600, DisableSleep: true}
		plat := NewStaticRigidBox(100, 120, 120, 12)
		plat.OneWay = true
		box := NewRigidBox(100, 80, 20, 20, 2)
		w.AddBody(plat, box)
		for range 60 {
			w.Step(dt)
		}
		// Platform top is 120 - 6 = 114; box center should rest around 104.
		if !(math.Abs(float64(box.Y-104)) <= 1.5) {
			t.Fatalf("box falling from above did not land on one-way platform: Y=%v", box.Y)
		}

		// 2. Jumping from below whose apex happens INSIDE the platform must NOT snap/pop upward.
		w2 := &RigidWorld{GravityY: 600, DisableSleep: true}
		plat2 := NewStaticRigidBox(100, 120, 120, 16) // spans Y in [112, 128]
		plat2.OneWay = true
		jumper := NewRigidBox(100, 145, 20, 20, 1) // top at 135, 7px below bottom
		// v^2 / (2g) = 190^2 / 1200 ~= 30px -> center peaks around 115 (inside platform) then falls back down.
		jumper.VY = -190
		w2.AddBody(plat2, jumper)
		minY := jumper.Y
		for range 60 {
			w2.Step(dt)
			minY = min(minY, jumper.Y)
		}
		// Must never have snapped to top (Y <= 102), and should have fallen back below the platform.
		if !(minY >= 108) {
			t.Fatalf("jumper snapped upward through one-way platform: minY=%v", minY)
		}
		if !(jumper.Y >= 140) {
			t.Fatalf("jumper did not fall back below platform after apex inside it: Y=%v", jumper.Y)
		}

		// 3. Jumping fully through clears top and then lands cleanly on the way down.
		w3 := &RigidWorld{GravityY: 600, DisableSleep: true}
		plat3 := NewStaticRigidBox(100, 120, 120, 12)
		plat3.OneWay = true
		hero := NewRigidBox(100, 150, 20, 20, 1)
		hero.VY = -380
		w3.AddBody(plat3, hero)
		for range 120 {
			w3.Step(dt)
		}
		if !(math.Abs(float64(hero.Y-104)) <= 1.5) {
			t.Fatalf("hero jumping through one-way platform did not land on top: Y=%v", hero.Y)
		}
	})

	t.Run("tilted_ramp_and_vertical_one_way_door", func(t *testing.T) {
		// Vertical one-way door blocking motion from the left (normal = (-1, 0)).
		w := &RigidWorld{GravityY: 0, DisableSleep: true}
		door := NewStaticRigidBox(100, 100, 12, 80)
		door.OneWay = true
		door.OneWayNormalX = -1
		door.OneWayNormalY = 0
		fromLeft := NewRigidBox(70, 100, 16, 16, 1)
		fromLeft.VX = 240
		fromRight := NewRigidBox(130, 100, 16, 16, 1)
		fromRight.VX = -240
		w.AddBody(door, fromLeft, fromRight)
		w.IgnoreCollision(fromLeft, fromRight)

		for range 45 {
			w.Step(dt)
		}
		// fromLeft must stop on the left side of the door (X <= 100 - 6 - 8 = 86).
		if !(fromLeft.X <= 88) {
			t.Fatalf("body from blocking side passed one-way door: X=%v", fromLeft.X)
		}
		// fromRight must pass cleanly to the left side of the door.
		if !(fromRight.X <= 60) {
			t.Fatalf("body from behind was blocked by one-way door: X=%v", fromRight.X)
		}

		// Rotated static one-way ramp (default normal derived from Angle).
		wRamp := &RigidWorld{GravityY: 600, DisableSleep: true}
		ramp := NewStaticRigidBox(100, 120, 160, 10)
		ramp.Angle = -0.3
		ramp.OneWay = true
		ballAbove := NewRigidBox(100, 80, 14, 14, 1)
		ballBelow := NewRigidBox(100, 155, 14, 14, 1)
		ballBelow.VY = -380
		wRamp.AddBody(ramp, ballAbove, ballBelow)
		wRamp.IgnoreCollision(ballAbove, ballBelow)
		for range 25 {
			wRamp.Step(dt)
		}
		// ballAbove should stay above the ramp and slide down-left along its slope.
		if !(ballAbove.Y <= 130) || !(ballAbove.VX < -5) {
			t.Fatalf("ballAbove did not slide along tilted one-way ramp: pos=(%v,%v) vel=(%v,%v)", ballAbove.X, ballAbove.Y, ballAbove.VX, ballAbove.VY)
		}
		// ballBelow should pass cleanly above the ramp center.
		if !(ballBelow.Y <= 105) {
			t.Fatalf("ballBelow was blocked by tilted one-way ramp from underneath: Y=%v", ballBelow.Y)
		}
	})

	t.Run("kinematic_moving_one_way_platform", func(t *testing.T) {
		// Rising kinematic one-way platform catches and lifts a resting body.
		wUp := &RigidWorld{GravityY: 600, DisableSleep: true}
		platUp := NewStaticRigidBox(100, 140, 100, 12)
		platUp.Static = false
		platUp.Kinematic = true
		platUp.OneWay = true
		platUp.VY = -120
		crate := NewRigidBox(100, 115, 20, 20, 1)
		wUp.AddBody(platUp, crate)
		for range 30 {
			wUp.Step(dt)
		}
		// After 0.5s platUp is at Y=80 (top=74); crate should be lifted above Y=70.
		if !(crate.Y <= 70) {
			t.Fatalf("rising kinematic one-way platform dropped crate: platY=%v crateY=%v", platUp.Y, crate.Y)
		}

		// Descending kinematic one-way platform passes cleanly through a body below it.
		wDown := &RigidWorld{GravityY: 0, DisableSleep: true}
		platDown := NewStaticRigidBox(100, 80, 100, 12)
		platDown.Static = false
		platDown.Kinematic = true
		platDown.OneWay = true
		platDown.VY = 180
		target := NewRigidBox(100, 110, 20, 20, 1)
		wDown.AddBody(platDown, target)
		for range 30 {
			wDown.Step(dt)
		}
		// platDown passes from Y=80 to Y=170; target should remain untouched at Y=110.
		if !(math.Abs(float64(target.Y-110)) <= 1e-2) {
			t.Fatalf("descending kinematic one-way platform disturbed body below: targetY=%v", target.Y)
		}
	})

	t.Run("ccd_fast_body_blocks_front_passes_behind", func(t *testing.T) {
		w := &RigidWorld{GravityY: 0, DisableSleep: true}
		plat := NewStaticRigidBox(100, 100, 200, 6) // thin platform Y in [97, 103]
		plat.OneWay = true

		down := NewRigidBox(60, 60, 12, 12, 1)
		down.Bullet = true
		down.VY = 4000 // moves 66px/step across thin platform from above

		up := NewRigidBox(140, 140, 12, 12, 1)
		up.Bullet = true
		up.VY = -4000 // moves 66px/step across thin platform from below

		w.AddBody(plat, down, up)
		w.Step(dt)
		if !(down.Y <= 97) {
			t.Fatalf("CCD bullet falling from front tunneled through one-way platform: Y=%v", down.Y)
		}
		if !(up.Y < 97) {
			t.Fatalf("CCD bullet rising from behind was stopped by one-way platform: Y=%v", up.Y)
		}
	})

	t.Run("world_move_and_slide_one_way_rigid_and_directional_body", func(t *testing.T) {
		rw := &RigidWorld{}
		oneWayRigid := NewStaticRigidBox(100, 100, 100, 10) // top at Y=95
		oneWayRigid.OneWay = true
		rw.AddBody(oneWayRigid)

		w := &World{RigidWorld: rw}
		// Directional vertical one-way Body blocking motion from left (normal = (-1, 0)).
		door := NewBoxBody(200, 60, 10, 80)
		door.OneWay = true
		door.OneWayNormalX = -1
		door.OneWayNormalY = 0
		w.Add(door)

		// Default OneWay Body (backwards compatibility: zero normal -> uses MoveOptions.Up).
		legacyLedge := NewBoxBody(260, 100, 60, 10)
		legacyLedge.OneWay = true
		w.Add(legacyLedge)

		// 1. Moving down onto oneWayRigid stops on top (Y=95-16=79).
		m1 := NewBoxBody(92, 70, 16, 16)
		m1.VY = 300
		w.Add(m1)
		res := w.MoveAndSlide(m1, dt*4)
		if !res.OnFloor || !(math.Abs(float64(m1.Shape.Box.Y-79)) <= 0.5) {
			t.Fatalf("mover did not land on RigidBody.OneWay: OnFloor=%v Y=%v", res.OnFloor, m1.Shape.Box.Y)
		}
		// OneWayDrop passes through oneWayRigid.
		m1.OneWayDrop = true
		m1.VY = 300
		res = w.MoveAndSlide(m1, dt*4)
		if res.OnFloor || !(m1.Shape.Box.Y > 85) {
			t.Fatalf("OneWayDrop did not pass through RigidBody.OneWay: OnFloor=%v Y=%v", res.OnFloor, m1.Shape.Box.Y)
		}

		// 2. Moving up from below oneWayRigid passes through cleanly (place m2 clear of m1).
		w.Remove(m1)
		m2 := NewBoxBody(92, 112, 16, 16)
		m2.VY = -600
		w.Add(m2)
		res = w.MoveAndSlide(m2, dt*4)
		if len(res.Collisions) != 0 || !(m2.Shape.Box.Y <= 85) {
			t.Fatalf("mover rising through RigidBody.OneWay was blocked: colls=%d Y=%v", len(res.Collisions), m2.Shape.Box.Y)
		}

		// 3. Directional one-way Body: moving right hits left face; moving left passes right through.
		mLeft := NewBoxBody(176, 90, 16, 16)
		mLeft.VX = 600
		w.Add(mLeft)
		res = w.MoveAndSlideWith(mLeft, dt*4, MoveOptions{Mode: MotionFloating})
		if !res.OnWall || !(mLeft.Shape.Box.X <= 184.5) {
			t.Fatalf("directional one-way Body did not block front side: OnWall=%v X=%v", res.OnWall, mLeft.Shape.Box.X)
		}
		w.Remove(mLeft)

		mRight := NewBoxBody(214, 90, 16, 16)
		mRight.VX = -600
		w.Add(mRight)
		res = w.MoveAndSlideWith(mRight, dt*4, MoveOptions{Mode: MotionFloating})
		if len(res.Collisions) != 0 || !(mRight.Shape.Box.X <= 180) {
			t.Fatalf("directional one-way Body blocked back side: colls=%d X=%v", len(res.Collisions), mRight.Shape.Box.X)
		}

		// 4. Legacy Body.OneWay with zero normal still lands from above.
		mLeg := NewBoxBody(280, 75, 16, 16)
		mLeg.VY = 300
		w.Add(mLeg)
		res = w.MoveAndSlide(mLeg, dt*4)
		if !res.OnFloor || !(math.Abs(float64(mLeg.Shape.Box.Y-84)) <= 0.5) {
			t.Fatalf("legacy Body.OneWay regression: OnFloor=%v Y=%v", res.OnFloor, mLeg.Shape.Box.Y)
		}
	})
}

func TestPairExceptionsIgnoreAllowCollision(t *testing.T) {
	const dt = time.Second / 60

	t.Run("rigid_world_contacts_sleep_ccd_sensors_and_removal", func(t *testing.T) {
		w := &RigidWorld{GravityY: 600}
		floor := NewStaticRigidBox(100, 120, 200, 20)
		box := NewRigidBox(100, 100, 20, 20, 1)
		sensor := NewStaticRigidBox(100, 100, 40, 40)
		sensor.Sensor = true
		unadded := NewRigidBox(0, 0, 10, 10, 1)
		w.AddBody(floor, box, sensor)

		// Safe no-ops for nil, self, and unadded bodies.
		w.IgnoreCollision(nil, box)
		w.IgnoreCollision(box, nil)
		w.IgnoreCollision(box, box)
		w.IgnoreCollision(box, unadded)
		if w.IsCollisionIgnored(box, box) || w.IsCollisionIgnored(box, unadded) || w.IsCollisionIgnored(nil, box) {
			t.Fatal("invalid pair should not report ignored")
		}

		// Let box settle and sleep on floor while overlapping sensor.
		for range 180 {
			w.Step(dt)
		}
		if !box.Sleeping() {
			t.Fatal("box did not sleep on floor")
		}

		// IgnoreCollision(floor, box) must wake box so it falls through floor; order-independent query.
		w.IgnoreCollision(box, floor)
		if !w.IsCollisionIgnored(floor, box) || !w.IsCollisionIgnored(box, floor) {
			t.Fatal("IsCollisionIgnored should be symmetric")
		}
		if box.Sleeping() {
			t.Fatal("IgnoreCollision did not wake sleeping box")
		}

		// Ignore sensor pair too: next step should emit ContactEnd for sensor and let box fall through floor.
		w.IgnoreCollision(sensor, box)
		var sawSensorEnd bool
		for range 20 {
			w.Step(dt)
			for _, ev := range w.SensorEvents() {
				if ev.Kind == ContactEnd && ev.Sensor == sensor && ev.Visitor == box {
					sawSensorEnd = true
				}
			}
		}
		if !sawSensorEnd {
			t.Fatal("ignoring active sensor pair did not emit SensorEvent ContactEnd")
		}
		if !(box.Y > 130) {
			t.Fatalf("box did not fall through ignored floor: Y=%v", box.Y)
		}

		// Bullet CCD must respect IgnoreCollision.
		wCCD := &RigidWorld{GravityY: 0, DisableSleep: true}
		wall := NewStaticRigidBox(120, 100, 10, 100)
		bullet := NewRigidBox(80, 100, 12, 12, 1)
		bullet.Bullet = true
		bullet.VX = 4000
		wCCD.AddBody(wall, bullet)
		wCCD.IgnoreCollision(wall, bullet)
		wCCD.Step(dt)
		if !(bullet.X >= 140) {
			t.Fatalf("CCD bullet did not pass through ignored wall: X=%v", bullet.X)
		}

		// AllowCollision wakes overlapping sleepers and separates them.
		wWake := &RigidWorld{GravityY: 0}
		a := NewRigidBox(100, 100, 20, 20, 1)
		b := NewRigidBox(108, 100, 20, 20, 1)
		wWake.AddBody(a, b)
		wWake.IgnoreCollision(a, b)
		for range 120 {
			wWake.Step(dt)
		}
		if !a.Sleeping() || !b.Sleeping() {
			t.Fatal("overlapping ignored pair did not fall asleep")
		}
		wWake.AllowCollision(a, b)
		if a.Sleeping() || b.Sleeping() {
			t.Fatal("AllowCollision did not wake sleeping pair")
		}
		for range 10 {
			wWake.Step(dt)
		}
		if !(b.X-a.X >= 18) {
			t.Fatalf("pair did not separate after AllowCollision: a.X=%v b.X=%v", a.X, b.X)
		}

		// Compound child sensor is also suppressed by IgnoreCollision.
		wComp := &RigidWorld{GravityY: 0, DisableSleep: true}
		compSensor := NewStaticRigidBody(CompoundShape(
			CompoundChild{Shape: BoxShape(Box{X: -10, Y: -10, W: 20, H: 20}), Sensor: true},
		))
		compSensor.X, compSensor.Y = 100, 100
		visitor := NewRigidBox(100, 100, 16, 16, 1)
		wComp.AddBody(compSensor, visitor)
		wComp.IgnoreCollision(compSensor, visitor)
		wComp.Step(dt)
		if len(wComp.SensorEvents()) != 0 {
			t.Fatalf("ignored compound child sensor still emitted events: %+v", wComp.SensorEvents())
		}
		wComp.AllowCollision(compSensor, visitor)
		wComp.Step(dt)
		if len(wComp.SensorEvents()) != 1 || wComp.SensorEvents()[0].Kind != ContactBegin {
			t.Fatalf("allowing compound child sensor did not emit ContactBegin: %+v", wComp.SensorEvents())
		}

		// RemoveBody cleans up pair exceptions.
		w.RemoveBody(box)
		if w.IsCollisionIgnored(floor, box) {
			t.Fatal("RemoveBody did not clean up ignored pair")
		}
		w.AddBody(box)
		if w.IsCollisionIgnored(floor, box) {
			t.Fatal("re-added body should not inherit stale ignored pair")
		}
	})

	t.Run("world_move_and_slide_pair_exceptions", func(t *testing.T) {
		w := &World{}
		mover := NewBoxBody(0, 0, 16, 16)
		wall := NewBoxBody(32, 0, 16, 64)
		unadded := NewBoxBody(100, 0, 16, 16)
		w.Add(mover, wall)

		w.IgnoreCollision(nil, wall)
		w.IgnoreCollision(mover, mover)
		w.IgnoreCollision(mover, unadded)
		if w.IsCollisionIgnored(mover, unadded) {
			t.Fatal("unadded body should not be ignored")
		}

		w.IgnoreCollision(wall, mover)
		if !w.IsCollisionIgnored(mover, wall) || !w.IsCollisionIgnored(wall, mover) {
			t.Fatal("World.IsCollisionIgnored should be symmetric")
		}

		mover.VX = 600
		res := w.MoveAndSlideWith(mover, dt*8, MoveOptions{Mode: MotionFloating})
		if len(res.Collisions) != 0 || !(mover.Shape.Box.X >= 60) {
			t.Fatalf("mover blocked by ignored body: colls=%d X=%v", len(res.Collisions), mover.Shape.Box.X)
		}

		w.AllowCollision(mover, wall)
		mover.Shape.Box.X = 0
		mover.VX = 600
		res = w.MoveAndSlideWith(mover, dt*8, MoveOptions{Mode: MotionFloating})
		if !res.OnWall || !(mover.Shape.Box.X <= 16.5) {
			t.Fatalf("mover not blocked after AllowCollision: OnWall=%v X=%v", res.OnWall, mover.Shape.Box.X)
		}

		w.IgnoreCollision(mover, wall)
		w.Remove(wall)
		if w.IsCollisionIgnored(mover, wall) {
			t.Fatal("World.Remove did not clean up ignored pair")
		}
	})
}

func TestRigidWorldShouldCollideAndPreSolve(t *testing.T) {
	const dt = time.Second / 60

	t.Run("should_collide_canonical_order_contacts_ccd_sensors", func(t *testing.T) {
		w := &RigidWorld{GravityY: 600, DisableSleep: true}
		floor := NewStaticRigidBox(100, 120, 200, 20)
		box := NewRigidBox(100, 100, 20, 20, 1)
		sensor := NewStaticRigidBox(100, 95, 24, 16)
		sensor.Sensor = true
		wall := NewStaticRigidBox(260, 100, 10, 100)
		bullet := NewRigidBox(220, 100, 12, 12, 1)
		bullet.Bullet = true
		bullet.VX = 4000
		w.AddBody(floor, box, sensor, wall, bullet)

		suppressFloor := false
		w.ShouldCollide = func(a, b *RigidBody) bool {
			if a.index >= b.index {
				t.Errorf("ShouldCollide called out of canonical order: a.index=%d b.index=%d", a.index, b.index)
			}
			if (a == wall && b == bullet) || (a == box && b == sensor) {
				return false
			}
			if suppressFloor && a == floor && b == box {
				return false
			}
			return true
		}

		// Step several times so box lands on floor (ContactBegin), bullet passes wall, and sensor stays quiet.
		var sawFloorBegin bool
		for range 5 {
			w.Step(dt)
			for _, ev := range w.ContactEvents() {
				if ev.Kind == ContactBegin && ev.BodyA == floor && ev.BodyB == box {
					sawFloorBegin = true
				}
			}
			if len(w.SensorEvents()) != 0 {
				t.Fatalf("ShouldCollide=false did not suppress sensor events: %+v", w.SensorEvents())
			}
		}
		if !sawFloorBegin {
			t.Fatal("expected floor-box ContactBegin before suppressing")
		}
		if !(bullet.X >= 270) {
			t.Fatalf("ShouldCollide=false did not suppress CCD bullet vs wall: X=%v", bullet.X)
		}

		// Now suppress floor contact mid-touch -> ContactEnd must fire and box must fall.
		suppressFloor = true
		var sawEnd bool
		for range 25 {
			w.Step(dt)
			for _, ev := range w.ContactEvents() {
				if ev.Kind == ContactEnd && ev.BodyA == floor && ev.BodyB == box {
					sawEnd = true
				}
			}
		}
		if !sawEnd {
			t.Fatal("ShouldCollide turning false did not emit ContactEnd")
		}
		if !(box.Y > 130) {
			t.Fatalf("box did not fall after ShouldCollide returned false: Y=%v", box.Y)
		}
	})

	t.Run("presolve_disable_materials_conveyor_and_sanitization", func(t *testing.T) {
		// 1. Conveyor belt (TangentSpeed) works identically regardless of body order.
		for _, floorFirst := range []bool{true, false} {
			w := &RigidWorld{GravityY: 600}
			floor := NewStaticRigidBox(100, 120, 400, 20)
			floor.Friction = 1.0
			box := NewRigidBox(100, 100, 20, 20, 1)
			box.Friction = 1.0
			if floorFirst {
				w.AddBody(floor, box)
			} else {
				w.AddBody(box, floor)
			}
			w.PreSolve = func(c *PreSolveContact) {
				c.TangentSpeed = 80
			}
			for range 60 {
				w.Step(dt)
			}
			if !(box.X > 130) || !(box.VX >= 40) {
				t.Fatalf("floorFirst=%v: TangentSpeed conveyor did not drive box +X: X=%v VX=%v", floorFirst, box.X, box.VX)
			}
			if box.Sleeping() {
				t.Fatalf("floorFirst=%v: box fell asleep on active TangentSpeed conveyor", floorFirst)
			}
		}

		// 2. Friction and Restitution overrides + sanitization of NaN/Inf/negative values.
		wBounce := &RigidWorld{GravityY: 600, DisableSleep: true}
		floor := NewStaticRigidBox(100, 200, 300, 20)
		floor.Restitution = 0
		ball := NewRigidCircle(100, 120, 10, 1)
		ball.Restitution = 0
		wBounce.AddBody(floor, ball)
		wBounce.PreSolve = func(c *PreSolveContact) {
			c.Restitution = 0.9
		}
		bounced := false
		for range 45 {
			wBounce.Step(dt)
			if ball.VY < -100 {
				bounced = true
				break
			}
		}
		if !bounced {
			t.Fatalf("PreSolve Restitution override did not bounce ball: VY=%v", ball.VY)
		}

		// Sanitization of NaN / Inf / negative overrides.
		wSan := &RigidWorld{GravityY: 600, DisableSleep: true}
		fSan := NewStaticRigidBox(100, 120, 200, 20)
		bSan := NewRigidBox(100, 100, 20, 20, 1)
		bSan.VX = 100
		wSan.AddBody(fSan, bSan)
		wSan.PreSolve = func(c *PreSolveContact) {
			c.Friction = float32(math.NaN())
			c.Restitution = float32(math.Inf(-1))
			c.TangentSpeed = float32(math.Inf(1))
		}
		for range 10 {
			wSan.Step(dt)
		}
		if math.IsNaN(float64(bSan.X)) || math.IsNaN(float64(bSan.Y)) || math.IsNaN(float64(bSan.VX)) || math.IsNaN(float64(bSan.VY)) {
			t.Fatalf("non-finite PreSolve overrides polluted state: pos=(%v,%v) vel=(%v,%v)", bSan.X, bSan.Y, bSan.VX, bSan.VY)
		}
		// Friction was clamped to 0 so horizontal speed stays close to 100.
		if !(bSan.VX >= 95) {
			t.Fatalf("NaN Friction was not clamped to 0: VX=%v", bSan.VX)
		}

		// 3. PreSolve.Disable() suppresses tile and body contacts and emits ContactEnd.
		grid := NewGrid(10, 10, 16, 16)
		grid.FillRect(0, 6, 10, 1, TileSolid)
		wDis := &RigidWorld{GravityY: 600, Tiles: grid, DisableSleep: true}
		bDis := NewRigidBox(64, 86, 16, 16, 1)
		wDis.AddBody(bDis)
		disableTile := false
		var sawTilePreSolve bool
		wDis.PreSolve = func(c *PreSolveContact) {
			if c.Tile {
				sawTilePreSolve = true
			}
			if disableTile {
				c.Disable()
			}
		}
		for range 10 {
			wDis.Step(dt)
		}
		if !sawTilePreSolve {
			t.Fatal("PreSolve was not called for tile contact")
		}
		disableTile = true
		var sawTileEnd bool
		for range 15 {
			wDis.Step(dt)
			for _, ev := range wDis.ContactEvents() {
				if ev.Kind == ContactEnd && ev.Tile && ev.BodyA == bDis {
					sawTileEnd = true
				}
			}
		}
		if !sawTileEnd || !(bDis.Y >= 105) {
			t.Fatalf("PreSolve.Disable() did not end tile contact and let body fall: sawEnd=%v Y=%v", sawTileEnd, bDis.Y)
		}
	})
}

func TestRigidControlsSnapshotRestoreAndParallelDeterminism(t *testing.T) {
	const dt = time.Second / 60

	buildScene := func(workers int) (*RigidWorld, *RigidBody, *RigidBody) {
		w := &RigidWorld{GravityY: 600, Workers: workers}

		// Island 1: LockRotation + AllowSleep(false) + PreSolve conveyor
		f1 := NewStaticRigidBox(100, 140, 160, 16)
		b1 := NewRigidBox(100, 115, 20, 20, 2)
		b1.LockRotation = true
		b1.SetAllowSleep(false)

		// Island 2: Custom CenterOfMass on tilted ramp
		f2 := NewStaticRigidBox(340, 140, 160, 16)
		b2 := NewRigidBox(340, 110, 30, 16, 3)
		b2.SetCenterOfMass(core.Point{X: 8, Y: 4})
		b2.Angle = 0.2

		// Island 3: One-way platform + jumper currently mid-pass-through + ignored pair
		plat := NewStaticRigidBox(580, 130, 120, 16)
		plat.OneWay = true
		jumper := NewRigidBox(580, 152, 18, 18, 1)
		jumper.VY = -185 // apex inside platform -> enters oneWayPassThrough

		ghost := NewRigidBox(580, 100, 16, 16, 1)

		// Island 4: Explicit zero CustomCenterOfMass on off-origin polygon
		poly := NewBoxPolygon(810, 100, 20, 12, 0)
		bPoly := &RigidBody{Shape: PolygonShape(poly), X: 800, Y: 100, Mass: 2}
		bPoly.SetCenterOfMass(core.Point{X: 0, Y: 0})
		f4 := NewStaticRigidBox(800, 140, 160, 16)

		w.AddBody(f1, b1, f2, b2, plat, jumper, ghost, bPoly, f4)
		w.IgnoreCollision(plat, ghost)
		w.IgnoreCollision(jumper, ghost)

		w.ShouldCollide = func(a, b *RigidBody) bool {
			return !(a == b1 && b == ghost)
		}
		w.PreSolve = func(c *PreSolveContact) {
			if c.BodyA == f1 || c.BodyB == f1 {
				c.TangentSpeed = 40
				c.Friction = 0.7
			}
		}
		return w, jumper, plat
	}

	// 1. Workers == 1 vs Workers == 4 bit-identical determinism.
	w1, _, _ := buildScene(1)
	w4, _, _ := buildScene(4)
	for step := range 90 {
		w1.Step(dt)
		w4.Step(dt)
		if h1, h4 := w1.Checksum(), w4.Checksum(); h1 != h4 {
			t.Fatalf("step %d parallel determinism mismatch: workers=1 %#x vs workers=4 %#x", step, h1, h4)
		}
	}

	// 2. Save mid-pass-through -> JSON -> Restore -> bit-identical continuation.
	wLive, jumperLive, platLive := buildScene(1)
	for range 12 {
		wLive.Step(dt)
	}
	if !wLive.isOneWayPassThrough(platLive, jumperLive) {
		t.Fatal("expected jumper to be mid-pass-through at save step")
	}
	snap := wLive.Save()
	if snap.Version != SnapshotVersion {
		t.Fatalf("snap.Version = %d, want %d", snap.Version, SnapshotVersion)
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	var decoded RigidWorldSnapshot
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	wRestored, _, _ := buildScene(1)
	if err := wRestored.Restore(decoded); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if wRestored.Checksum() != wLive.Checksum() {
		t.Fatalf("checksum mismatch immediately after Restore: %#x vs %#x", wRestored.Checksum(), wLive.Checksum())
	}
	for step := range 60 {
		wLive.Step(dt)
		wRestored.Step(dt)
		if wLive.Checksum() != wRestored.Checksum() {
			t.Fatalf("post-restore divergence at step %d: live=%#x restored=%#x", step, wLive.Checksum(), wRestored.Checksum())
		}
	}

	// 3. World snapshot round-trip for OneWayNormal/Margin and IgnoredPairs.
	kw := &World{}
	kb1 := NewBoxBody(10, 20, 16, 16)
	kb2 := NewBoxBody(50, 20, 16, 40)
	kb2.OneWay = true
	kb2.OneWayNormalX = -1
	kb2.OneWayNormalY = 0
	kb2.OneWayMargin = 3.5
	kw.Add(kb1, kb2)
	kw.IgnoreCollision(kb1, kb2)
	wsnap := kw.Save()
	wraw, err := json.Marshal(wsnap)
	if err != nil {
		t.Fatalf("World json.Marshal: %v", err)
	}
	var wdec WorldSnapshot
	if err := json.Unmarshal(wraw, &wdec); err != nil {
		t.Fatalf("World json.Unmarshal: %v", err)
	}
	kw2 := &World{}
	if err := kw2.Restore(wdec); err != nil {
		t.Fatalf("World Restore: %v", err)
	}
	if kw2.Checksum() != kw.Checksum() {
		t.Fatalf("World checksum mismatch: %#x vs %#x", kw2.Checksum(), kw.Checksum())
	}
	if !kw2.IsCollisionIgnored(kw2.Bodies[0], kw2.Bodies[1]) {
		t.Fatal("World Restore lost IgnoredPairs")
	}
	if kw2.Bodies[1].OneWayNormalX != -1 || kw2.Bodies[1].OneWayMargin != 3.5 {
		t.Fatalf("World Restore lost OneWay fields: %+v", kw2.Bodies[1])
	}

	// 4. Legacy v7 RigidWorldSnapshot restores AllowSleep == true.
	v7 := wLive.Save()
	v7.Version = 7
	for i := range v7.Bodies {
		v7.Bodies[i].AllowSleep = false
		v7.Bodies[i].AllowSleepSet = false
	}
	wLegacy := &RigidWorld{}
	if err := wLegacy.Restore(v7); err != nil {
		t.Fatalf("legacy v7 Restore failed: %v", err)
	}
	for i, b := range wLegacy.Bodies {
		if !b.EffectiveAllowSleep() {
			t.Fatalf("legacy v7 body %d EffectiveAllowSleep() = false, want true", i)
		}
	}

	// 5. Validation rejects corrupt snapshots atomically without mutating live world.
	beforeHash := wLive.Checksum()
	badIgnored := snap
	badIgnored.IgnoredPairs = []IgnoredPairSnapshot{{BodyAIndex: 0, BodyBIndex: 0}}
	if err := wLive.Restore(badIgnored); err == nil {
		t.Fatal("expected error for self IgnoredPair")
	}
	badPass := snap
	badPass.OneWayPassThrough = []IgnoredPairSnapshot{{BodyAIndex: 0, BodyBIndex: 999}}
	if err := wLive.Restore(badPass); err == nil {
		t.Fatal("expected error for out-of-range OneWayPassThrough")
	}
	badCOM := snap
	badCOM.Bodies = append([]RigidBodySnapshot(nil), snap.Bodies...)
	badCOM.Bodies[0].CenterOfMassX = float32(math.NaN())
	if err := wLive.Restore(badCOM); err == nil {
		t.Fatal("expected error for NaN CenterOfMassX")
	}
	if wLive.Checksum() != beforeHash {
		t.Fatal("failed Restore mutated live RigidWorld")
	}

	badWorld := wsnap
	badWorld.IgnoredPairs = []IgnoredPairSnapshot{{BodyAIndex: -1, BodyBIndex: 1}}
	if err := kw.Restore(badWorld); err == nil {
		t.Fatal("expected error for negative World IgnoredPair index")
	}
}

func TestPreSolveDisableTileSeamNoGhostSentinel(t *testing.T) {
	const dt = time.Second / 60

	// Step 1 disable on a box straddling a 2-tile seam: zero ContactBegin, zero cached contacts, falls through.
	t.Run("disable_on_step_1_straddling_two_tiles", func(t *testing.T) {
		grid := NewGrid(12, 12, 16, 16)
		grid.FillRect(0, 6, 12, 1, TileSolid) // top at Y = 96
		w := &RigidWorld{GravityY: 600, Tiles: grid, DisableSleep: true}
		// X=80 straddles the seam between col 4 (64..80) and col 5 (80..96); bottom at 96.5 overlaps both tiles.
		box := NewRigidBox(80, 88.5, 20, 16, 1)
		w.AddBody(box)
		w.PreSolve = func(c *PreSolveContact) {
			if c.Tile {
				c.Disable()
			}
		}

		w.Step(dt)
		if len(w.ContactEvents()) != 0 {
			t.Fatalf("PreSolve.Disable on step 1 emitted bogus events: %+v", w.ContactEvents())
		}
		if len(w.contacts) != 0 {
			t.Fatalf("PreSolve.Disable left ghost cached contacts: %d", len(w.contacts))
		}
		for range 15 {
			w.Step(dt)
		}
		if !(box.Y >= 110) {
			t.Fatalf("box did not fall through disabled 2-tile seam: Y=%v", box.Y)
		}
	})

	// Disable after landing on a 2-tile seam: immediate ContactEnd and zero cached contacts.
	t.Run("disable_after_landing_emits_immediate_contact_end", func(t *testing.T) {
		grid := NewGrid(12, 12, 16, 16)
		grid.FillRect(0, 6, 12, 1, TileSolid)
		w := &RigidWorld{GravityY: 600, Tiles: grid, DisableSleep: true}
		box := NewRigidBox(80, 88, 20, 16, 1)
		w.AddBody(box)
		disable := false
		w.PreSolve = func(c *PreSolveContact) {
			if disable && c.Tile {
				c.Disable()
			}
		}
		for range 10 {
			w.Step(dt)
		}
		if len(w.touching) == 0 {
			t.Fatal("box did not establish tile contact on 2-tile seam")
		}

		disable = true
		w.Step(dt)
		var sawEnd bool
		for _, ev := range w.ContactEvents() {
			if ev.Kind == ContactEnd && ev.Tile && ev.BodyA == box {
				sawEnd = true
			}
			if ev.Kind == ContactBegin {
				t.Fatalf("unexpected ContactBegin when disabling tile seam: %+v", ev)
			}
		}
		if !sawEnd {
			t.Fatalf("disabling 2-tile seam did not emit immediate ContactEnd: events=%+v", w.ContactEvents())
		}
		if len(w.contacts) != 0 {
			t.Fatalf("disabling 2-tile seam left ghost cached contacts: %d", len(w.contacts))
		}
	})
}

func TestOneWaySpeculativeDistancePolygonCapsuleCompound(t *testing.T) {
	const dt = time.Second / 60

	makeShapes := []struct {
		name  string
		build func() *RigidBody
	}{
		{
			name: "polygon",
			build: func() *RigidBody {
				p := NewBoxPolygon(100, 100, 20, 16, 0)
				return NewRigidBody(PolygonShape(p), 2)
			},
		},
		{
			name: "capsule",
			build: func() *RigidBody {
				c := CapsuleShape(Capsule{X1: 94, Y1: 100, X2: 106, Y2: 100, R: 8})
				return NewRigidBody(c, 2)
			},
		},
		{
			name: "compound",
			build: func() *RigidBody {
				comp := CompoundShape(
					CompoundChild{Shape: BoxShape(Box{X: -10, Y: -8, W: 10, H: 16}), OffsetX: -5},
					CompoundChild{Shape: BoxShape(Box{X: -10, Y: -8, W: 10, H: 16}), OffsetX: 5},
				)
				b := NewRigidBody(comp, 2)
				b.X, b.Y = 100, 100
				return b
			},
		},
	}

	for _, tc := range makeShapes {
		t.Run(tc.name+"_speculative_hop_and_landing", func(t *testing.T) {
			w := &RigidWorld{GravityY: 600, DisableSleep: true}
			plat := NewStaticRigidBox(100, 114.5, 160, 12) // top at 108.5; body bottom at 108 -> gap = 0.5px (< speculativeDistance = 1.0)
			plat.OneWay = true
			b := tc.build()
			b.VY = -12 // tiny upward hop inside speculativeDistance without overlapping
			w.AddBody(plat, b)

			for range 45 {
				w.Step(dt)
			}
			// Must NOT poison oneWayPassThrough; must land on top (~Y=100.5).
			if !(b.Y <= 105) {
				t.Fatalf("%s fell through one-way platform after speculative hop: Y=%v", tc.name, b.Y)
			}
		})

		t.Run(tc.name+"_jump_through_and_land_at_speculative_apex", func(t *testing.T) {
			w := &RigidWorld{GravityY: 600, DisableSleep: true}
			plat := NewStaticRigidBox(100, 120, 160, 10) // Y in [115, 125]
			plat.OneWay = true
			b := tc.build()
			b.Y = 142
			b.VY = -310 // clears top of platform and turns around near top
			w.AddBody(plat, b)

			for range 90 {
				w.Step(dt)
			}
			if !(b.Y <= 112) || !(b.Y >= 95) {
				t.Fatalf("%s did not land cleanly on top after clearing one-way platform: Y=%v", tc.name, b.Y)
			}
		})
	}

	// Sleeping pair inside oneWayPassThrough must survive steps where another body is awake.
	t.Run("sleeping_pair_preserved_in_oneWayPassThrough", func(t *testing.T) {
		w := &RigidWorld{GravityY: 0}
		plat := NewStaticRigidBox(100, 100, 80, 20)
		plat.OneWay = true
		sleeper := NewRigidBox(100, 105, 16, 16, 1) // overlapping from bottom half -> enters pass-through
		sleeper.VY = -1
		mover := NewRigidBox(300, 100, 16, 16, 1)
		mover.VX = 20
		mover.SetAllowSleep(false)
		w.AddBody(plat, sleeper, mover)

		w.Step(dt)
		if !w.isOneWayPassThrough(plat, sleeper) {
			t.Fatal("expected sleeper to enter oneWayPassThrough")
		}
		sleeper.VY = 0
		for range 120 {
			w.Step(dt)
		}
		if !sleeper.Sleeping() {
			t.Fatal("expected zero-gravity sleeper to fall asleep")
		}
		if !w.isOneWayPassThrough(plat, sleeper) {
			t.Fatal("sleeping pair was dropped from oneWayPassThrough while mover stepped")
		}
	})
}

func TestCustomCenterOfMassMotorJointRevoluteLimitAndClearFreeShape(t *testing.T) {
	const dt = time.Second / 60

	t.Run("motor_joint_does_not_jump_with_custom_com", func(t *testing.T) {
		w := &RigidWorld{GravityY: 0, DisableSleep: true}
		a := NewStaticRigidBox(100, 100, 20, 20)
		b := NewRigidBox(160, 110, 30, 20, 2)
		b.SetCenterOfMass(core.Point{X: 14, Y: -6})
		j := NewMotorJoint(a, b, 500, 500)
		w.AddBody(a, b)
		w.AddJoint(j)

		startX, startY, startAng := b.X, b.Y, b.Angle
		w.Step(dt)
		if !(math.Abs(float64(b.X-startX)) <= 1e-3) || !(math.Abs(float64(b.Y-startY)) <= 1e-3) || !(math.Abs(float64(b.Angle-startAng)) <= 1e-3) {
			t.Fatalf("NewMotorJoint jumped custom-COM body on Step 1: start=(%v,%v,%v) got=(%v,%v,%v)", startX, startY, startAng, b.X, b.Y, b.Angle)
		}
	})

	t.Run("revolute_limit_position_cleanup_rotates_around_world_com", func(t *testing.T) {
		w := &RigidWorld{GravityY: 0, DisableSleep: true, EnablePositionCleanup: true}
		a := NewStaticRigidBox(100, 100, 10, 10)
		b := NewRigidBox(100, 100, 40, 10, 2)
		b.SetCenterOfMass(core.Point{X: 16, Y: 0})
		b.Angle = 0.6 // starts past upper limit
		j := NewRevoluteJoint(a, b, core.Point{X: 100, Y: 100})
		j.ReferenceAngle = 0
		j.EnableLimit = true
		j.LowerAngle = 0
		j.UpperAngle = 0.2
		j.Softness = JointSoftness{Hertz: 5, DampingRatio: 0.7} // soft=true skips point projection in solvePosition so angular limit projection is tested in isolation
		w.AddBody(a, b)
		w.AddJoint(j)

		// Prepare joint state and invoke solvePosition directly to isolate angular limit projection.
		w.Step(dt)
		b.Angle = 0.6
		comBefore := b.WorldCenterOfMass()
		j.solvePosition()
		comAfter := b.WorldCenterOfMass()
		if !(math.Hypot(float64(comAfter.X-comBefore.X), float64(comAfter.Y-comBefore.Y)) <= 1e-3) {
			t.Fatalf("RevoluteJoint.solvePosition angular limit shifted WorldCenterOfMass: before=%+v after=%+v", comBefore, comAfter)
		}
		if !(b.Angle <= 0.21) {
			t.Fatalf("RevoluteJoint.solvePosition did not clamp angular limit: Angle=%v", b.Angle)
		}
	})

	t.Run("clear_center_of_mass_recenters_free_shapes_preserving_world_geometry", func(t *testing.T) {
		// Polygon at non-zero angle with off-centroid COM.
		poly := NewBoxPolygon(60, 50, 20, 10, 0)
		pb := &RigidBody{Shape: PolygonShape(poly), X: 50, Y: 50, Mass: 3, Angle: 0.4}
		pb.SetCenterOfMass(core.Point{X: 0, Y: 0})
		pb.syncShape()
		boundsBefore := pb.Shape.Bounds()
		cxBefore, cyBefore := pb.Shape.Centroid()

		pb.ClearCenterOfMass()
		boundsAfter := pb.Shape.Bounds()
		if !(math.Abs(float64(boundsAfter.X-boundsBefore.X)) <= 1e-2) || !(math.Abs(float64(boundsAfter.Y-boundsBefore.Y)) <= 1e-2) ||
			!(math.Abs(float64(boundsAfter.W-boundsBefore.W)) <= 1e-2) || !(math.Abs(float64(boundsAfter.H-boundsBefore.H)) <= 1e-2) {
			t.Fatalf("ClearCenterOfMass shifted polygon world bounds: before=%+v after=%+v", boundsBefore, boundsAfter)
		}
		if !(math.Abs(float64(pb.X-cxBefore)) <= 1e-2) || !(math.Abs(float64(pb.Y-cyBefore)) <= 1e-2) {
			t.Fatalf("ClearCenterOfMass did not recenter polygon pose: got=(%v,%v) want=(%v,%v)", pb.X, pb.Y, cxBefore, cyBefore)
		}
		wantPolyI := PolygonShape(poly).MomentOfInertia(3)
		if !(math.Abs(float64(pb.Inertia-wantPolyI)) <= 1e-1) {
			t.Fatalf("ClearCenterOfMass polygon Inertia=%v, want %v", pb.Inertia, wantPolyI)
		}

		// Compound at non-zero angle with off-centroid COM.
		comp := CompoundShape(
			CompoundChild{Shape: BoxShape(Box{X: 0, Y: -5, W: 20, H: 10}), OffsetX: 20},
		)
		cb := &RigidBody{Shape: comp, X: 0, Y: 0, Mass: 4, Angle: 0.3}
		cb.SetCenterOfMass(core.Point{X: 0, Y: 0})
		cb.syncShape()
		cBoundsBefore := cb.Shape.Bounds()
		cCxBefore, cCyBefore := cb.Shape.Centroid()

		cb.ClearCenterOfMass()
		cBoundsAfter := cb.Shape.Bounds()
		if !(math.Abs(float64(cBoundsAfter.X-cBoundsBefore.X)) <= 1e-2) || !(math.Abs(float64(cBoundsAfter.Y-cBoundsBefore.Y)) <= 1e-2) {
			t.Fatalf("ClearCenterOfMass shifted compound world bounds: before=%+v after=%+v", cBoundsBefore, cBoundsAfter)
		}
		if !(math.Abs(float64(cb.X-cCxBefore)) <= 1e-2) || !(math.Abs(float64(cb.Y-cCyBefore)) <= 1e-2) {
			t.Fatalf("ClearCenterOfMass did not recenter compound pose: got=(%v,%v) want=(%v,%v)", cb.X, cb.Y, cCxBefore, cCyBefore)
		}
		wantCompI := comp.MomentOfInertia(4)
		if !(math.Abs(float64(cb.Inertia-wantCompI)) <= 1e-1) {
			t.Fatalf("ClearCenterOfMass compound Inertia=%v, want %v", cb.Inertia, wantCompI)
		}
	})

	t.Run("apply_impulse_at_point_before_first_step_initializes_local_shape", func(t *testing.T) {
		poly := NewBoxPolygon(60, 50, 20, 10, 0)
		pb := &RigidBody{
			Shape:        PolygonShape(poly),
			X:            50,
			Y:            50,
			Mass:         2,
			CenterOfMass: core.Point{X: 4, Y: 0},
		}
		pb.ApplyImpulseAtPoint(0, 40, core.Point{X: 70, Y: 50})
		if !(pb.InvInertia > 0) || pb.AngularVel == 0 || pb.X != 50 || pb.Y != 50 {
			t.Fatalf("ApplyImpulseAtPoint before Step failed: X=%v Y=%v InvI=%v AngVel=%v", pb.X, pb.Y, pb.InvInertia, pb.AngularVel)
		}
	})
}

func TestShouldCollideAndDirectMutationsWakeSleepingBodies(t *testing.T) {
	const dt = time.Second / 60

	t.Run("should_collide_flipping_false_wakes_sleeping_resting_body", func(t *testing.T) {
		w := &RigidWorld{GravityY: 600}
		floor := NewStaticRigidBox(100, 120, 200, 20)
		box := NewRigidBox(100, 100, 20, 20, 1)
		w.AddBody(floor, box)

		allow := true
		w.ShouldCollide = func(a, b *RigidBody) bool {
			return allow
		}
		for range 180 {
			w.Step(dt)
		}
		if !box.Sleeping() {
			t.Fatal("box did not sleep on floor")
		}

		allow = false
		for range 25 {
			w.Step(dt)
		}
		if box.Sleeping() || !(box.Y >= 130) {
			t.Fatalf("ShouldCollide=false did not wake sleeping resting body: sleeping=%v Y=%v", box.Sleeping(), box.Y)
		}
	})

	t.Run("direct_lock_rotation_and_com_mutations_wake_sleeping_body", func(t *testing.T) {
		// Direct LockRotation = false on sleeping body balanced on an edge wakes it and lets it tip.
		w := &RigidWorld{GravityY: 600}
		ledge := NewStaticRigidBox(100, 120, 20, 20) // spans X in [90, 110]
		box := NewRigidBox(112, 100, 20, 20, 1)      // overhanging right edge while rotation-locked
		box.LockRotation = true
		w.AddBody(ledge, box)
		for range 180 {
			w.Step(dt)
		}
		if !box.Sleeping() {
			t.Fatal("locked overhanging box did not sleep")
		}

		box.LockRotation = false
		w.Step(dt)
		if box.Sleeping() || !(box.InvInertia > 0) {
			t.Fatalf("unlocking LockRotation did not wake sleeping body: sleeping=%v InvInertia=%v", box.Sleeping(), box.InvInertia)
		}

		// Direct CenterOfMass mutation on sleeping body wakes it (including all-sleeping fast path).
		w2 := &RigidWorld{GravityY: 600}
		floor := NewStaticRigidBox(100, 120, 200, 20)
		b2 := NewRigidBox(100, 100, 20, 20, 1)
		w2.AddBody(floor, b2)
		for range 180 {
			w2.Step(dt)
		}
		if !b2.Sleeping() {
			t.Fatal("b2 did not sleep")
		}
		b2.CenterOfMass = core.Point{X: 12, Y: 0}
		w2.Step(dt)
		if b2.Sleeping() {
			t.Fatal("direct CenterOfMass mutation did not wake sleeping body")
		}
	})

	t.Run("direct_allow_sleep_false_keeps_joint_island_awake", func(t *testing.T) {
		w := &RigidWorld{GravityY: 600}
		floorA := NewStaticRigidBox(100, 140, 200, 20)
		a1 := NewRigidBox(85, 120, 20, 20, 1)
		a2 := NewRigidBox(115, 120, 20, 20, 1)
		floorB := NewStaticRigidBox(400, 140, 200, 20)
		b1 := NewRigidBox(400, 120, 20, 20, 1)
		w.AddBody(floorA, a1, a2, floorB, b1)
		w.AddJoint(NewDistanceJoint(a1, a2, core.Point{X: 0, Y: 0}, core.Point{X: 0, Y: 0}, 30))

		for range 180 {
			w.Step(dt)
		}
		if !a1.Sleeping() || !a2.Sleeping() || !b1.Sleeping() {
			t.Fatalf("expected both islands asleep: a1=%v a2=%v b1=%v", a1.Sleeping(), a2.Sleeping(), b1.Sleeping())
		}

		// Direct field mutation on constructed body (allowSleepSet is already true).
		a1.AllowSleep = false
		for range 180 {
			w.Step(dt)
		}
		if a1.Sleeping() || a2.Sleeping() {
			t.Fatalf("joint-connected island should stay awake: a1=%v a2=%v", a1.Sleeping(), a2.Sleeping())
		}
		if !b1.Sleeping() {
			t.Fatal("independent island B should stay asleep")
		}
	})
}

func TestLockRotationAcrossAllJointTypes(t *testing.T) {
	const dt = time.Second / 60

	checkJoint := func(name string, setup func(w *RigidWorld) []*RigidBody) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			w := &RigidWorld{GravityY: 600, DisableSleep: true, EnablePositionCleanup: true}
			locked := setup(w)
			initAngles := make([]float32, len(locked))
			for i, b := range locked {
				initAngles[i] = b.Angle
			}
			for range 30 {
				w.Step(dt)
				for i, b := range locked {
					if b.InvInertia != 0 || b.AngularVel != 0 || b.Angle != initAngles[i] {
						t.Fatalf("%s rotated locked body %d: InvI=%v AngVel=%v Angle=%v want=%v", name, i, b.InvInertia, b.AngularVel, b.Angle, initAngles[i])
					}
				}
			}
		})
	}

	checkJoint("RevoluteJoint", func(w *RigidWorld) []*RigidBody {
		a := NewStaticRigidBox(100, 100, 10, 10)
		b := NewRigidBox(130, 100, 20, 20, 2)
		b.LockRotation = true
		b.Angle = 0.2
		j := NewRevoluteJoint(a, b, core.Point{X: 115, Y: 100})
		j.EnableMotor = true
		j.MotorSpeed = 10
		j.MaxMotorTorque = 5000
		j.EnableLimit = true
		j.LowerAngle = -0.1
		j.UpperAngle = 0.1
		w.AddBody(a, b)
		w.AddJoint(j)
		return []*RigidBody{b}
	})

	checkJoint("WeldJoint", func(w *RigidWorld) []*RigidBody {
		a := NewStaticRigidBox(100, 100, 10, 10)
		b := NewRigidBox(130, 100, 20, 20, 2)
		b.LockRotation = true
		b.Angle = 0.3
		j := NewWeldJoint(a, b, core.Point{X: 115, Y: 100})
		w.AddBody(a, b)
		w.AddJoint(j)
		return []*RigidBody{b}
	})

	checkJoint("PrismaticJoint", func(w *RigidWorld) []*RigidBody {
		a := NewStaticRigidBox(100, 100, 10, 10)
		b := NewRigidBox(130, 110, 20, 20, 2)
		b.LockRotation = true
		b.Angle = -0.15
		j := NewPrismaticJoint(a, b, core.Point{X: 115, Y: 100}, core.Point{X: 1, Y: 0})
		j.EnableMotor = true
		j.MotorSpeed = 80
		j.MaxMotorForce = 2000
		w.AddBody(a, b)
		w.AddJoint(j)
		return []*RigidBody{b}
	})

	checkJoint("WheelJoint", func(w *RigidWorld) []*RigidBody {
		a := NewStaticRigidBox(100, 100, 10, 10)
		b := NewRigidBox(100, 130, 20, 20, 2)
		b.LockRotation = true
		b.Angle = 0.1
		j := NewWheelJoint(a, b, core.Point{X: 100, Y: 130}, core.Point{X: 0, Y: 1})
		j.EnableMotor = true
		j.MotorSpeed = 15
		j.MaxMotorTorque = 5000
		w.AddBody(a, b)
		w.AddJoint(j)
		return []*RigidBody{b}
	})

	checkJoint("MotorJoint", func(w *RigidWorld) []*RigidBody {
		a := NewStaticRigidBox(100, 100, 10, 10)
		b := NewRigidBox(140, 100, 20, 20, 2)
		b.LockRotation = true
		b.Angle = 0.25
		j := NewMotorJoint(a, b, 2000, 5000)
		j.AngularOffset = 1.5
		w.AddBody(a, b)
		w.AddJoint(j)
		return []*RigidBody{b}
	})

	checkJoint("FrictionJoint", func(w *RigidWorld) []*RigidBody {
		a := NewStaticRigidBox(100, 100, 10, 10)
		b := NewRigidBox(120, 100, 20, 20, 2)
		b.LockRotation = true
		b.Angle = 0.4
		b.VX = 100
		j := NewFrictionJoint(a, b, core.Point{X: 110, Y: 100}, 2000, 5000)
		w.AddBody(a, b)
		w.AddJoint(j)
		return []*RigidBody{b}
	})

	checkJoint("GearJoint", func(w *RigidWorld) []*RigidBody {
		ground := NewStaticRigidBox(100, 100, 10, 10)
		b1 := NewRigidBox(100, 100, 20, 20, 2)
		b2 := NewRigidBox(150, 100, 20, 20, 2)
		b2.LockRotation = true
		b2.Angle = 0.1
		j1 := NewRevoluteJoint(ground, b1, core.Point{X: 100, Y: 100})
		j1.EnableMotor = true
		j1.MotorSpeed = 8
		j1.MaxMotorTorque = 5000
		j2 := NewRevoluteJoint(ground, b2, core.Point{X: 150, Y: 100})
		gear := NewGearJoint(j1, j2, 1.0)
		w.AddBody(ground, b1, b2)
		w.AddJoint(j1, j2, gear)
		return []*RigidBody{b2}
	})

	checkJoint("PulleyJoint", func(w *RigidWorld) []*RigidBody {
		a := NewRigidBox(80, 120, 20, 20, 1)
		b := NewRigidBox(160, 120, 20, 20, 4)
		a.LockRotation = true
		b.LockRotation = true
		a.Angle = 0.05
		b.Angle = -0.05
		j := NewPulleyJoint(a, b, core.Point{X: 80, Y: 40}, core.Point{X: 160, Y: 40}, core.Point{X: 88, Y: 112}, core.Point{X: 152, Y: 112}, 1.0)
		w.AddBody(a, b)
		w.AddJoint(j)
		return []*RigidBody{a, b}
	})
}

func TestOneWayRigidSlideCustomUpAndCCDOrdering(t *testing.T) {
	const dt = time.Second / 60

	t.Run("rigid_one_way_angle_zero_uses_rigidOneWayNormal_under_custom_up", func(t *testing.T) {
		rw := &RigidWorld{}
		plat := NewStaticRigidBox(100, 100, 100, 10) // Angle == 0, OneWayNormal == (0,0) -> world normal (0,-1)
		plat.OneWay = true
		rw.AddBody(plat)

		w := &World{RigidWorld: rw}
		// Mover falling downward onto top face with custom Up=(1,0) must still be blocked by plat's (0,-1) normal.
		mDown := NewBoxBody(92, 70, 16, 16)
		mDown.VY = 300
		w.Add(mDown)
		res := w.MoveAndSlideWith(mDown, dt*4, MoveOptions{UpX: 1, UpY: 0})
		if len(res.Collisions) == 0 || !(mDown.Shape.Box.Y <= 79.5) {
			t.Fatalf("RigidBody.OneWay at Angle=0 failed under custom Up: colls=%d Y=%v", len(res.Collisions), mDown.Shape.Box.Y)
		}
	})

	t.Run("ccd_culls_non_overlapping_aabb_before_should_collide_and_respects_presolve_disable", func(t *testing.T) {
		w := &RigidWorld{GravityY: 0, DisableSleep: true}
		farWall := NewStaticRigidBox(2000, 2000, 20, 20)
		nearWall := NewStaticRigidBox(120, 100, 20, 100)
		// Start slightly overlapping nearWall so PreSolve sees and disables the contact, with high VX that would trigger CCD.
		fast := NewRigidBox(104, 100, 16, 16, 1)
		fast.Bullet = true
		fast.VX = 3000
		w.AddBody(farWall, nearWall, fast)

		var sawFarInShouldCollide bool
		w.ShouldCollide = func(a, b *RigidBody) bool {
			if a == farWall || b == farWall {
				sawFarInShouldCollide = true
			}
			return true
		}
		w.PreSolve = func(c *PreSolveContact) {
			if (c.BodyA == nearWall && c.BodyB == fast) || (c.BodyA == fast && c.BodyB == nearWall) {
				c.Disable()
			}
		}

		w.Step(dt)
		if sawFarInShouldCollide {
			t.Fatal("CCD called ShouldCollide for distant body with non-overlapping swept AABB")
		}
		if !(fast.X >= 140) {
			t.Fatalf("CCD snapped back fast body whose contact was disabled by PreSolve: X=%v", fast.X)
		}
	})
}

func TestRigidControlsNonFiniteAndUnnormalizedInputs(t *testing.T) {
	const dt = time.Second / 60
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))

	// SetCenterOfMass with NaN/Inf is ignored safely.
	b := NewRigidBox(100, 100, 20, 20, 2)
	origInertia := b.Inertia
	b.SetCenterOfMass(core.Point{X: core.Points(nan), Y: 5})
	b.SetCenterOfMass(core.Point{X: 5, Y: core.Points(inf)})
	if b.CenterOfMass != (core.Point{}) || b.Inertia != origInertia {
		t.Fatalf("non-finite SetCenterOfMass mutated body: COM=%+v Inertia=%v", b.CenterOfMass, b.Inertia)
	}

	// Unnormalized OneWayNormal (0, -10) normalizes to (0, -1); NaN OneWayNormal and negative/NaN OneWayMargin fall back cleanly.
	plat := NewStaticRigidBox(100, 120, 120, 12)
	plat.OneWay = true
	plat.OneWayNormalX = 0
	plat.OneWayNormalY = -10
	plat.OneWayMargin = -5
	ux, uy := rigidOneWayNormal(plat)
	if !(math.Abs(ux) <= 1e-6) || !(math.Abs(uy-(-1)) <= 1e-6) {
		t.Fatalf("unnormalized OneWayNormal got (%v, %v), want (0, -1)", ux, uy)
	}
	if got := rigidOneWayMargin(plat); got != oneWayTileMargin {
		t.Fatalf("negative OneWayMargin got %v, want default %v", got, oneWayTileMargin)
	}

	plat.OneWayNormalX = nan
	plat.OneWayNormalY = nan
	plat.OneWayMargin = nan
	ux, uy = rigidOneWayNormal(plat)
	if math.IsNaN(ux) || math.IsNaN(uy) || !(math.Abs(uy-(-1)) <= 1e-6) {
		t.Fatalf("NaN OneWayNormal did not fall back cleanly: (%v, %v)", ux, uy)
	}
	if got := rigidOneWayMargin(plat); math.IsNaN(got) || got != oneWayTileMargin {
		t.Fatalf("NaN OneWayMargin did not fall back cleanly: %v", got)
	}

	w := &RigidWorld{GravityY: 600, DisableSleep: true}
	drop := NewRigidBox(100, 80, 20, 20, 1)
	w.AddBody(plat, drop)
	for range 45 {
		w.Step(dt)
	}
	if math.IsNaN(float64(drop.X)) || math.IsNaN(float64(drop.Y)) || !(math.Abs(float64(drop.Y-104)) <= 1.5) {
		t.Fatalf("box did not land cleanly on fallback one-way platform: (%v, %v)", drop.X, drop.Y)
	}
}
