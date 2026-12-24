package physics3d_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

func TestCharacterControllerMovingRotatingRisingPlatform10Seconds(t *testing.T) {
	run := func(t *testing.T, applyYaw bool) {
		t.Helper()
		w := physics3d.NewWorld()
		const (
			platHalfY = float32(0.5)
			linVX     = float32(1.4)
			linVY     = float32(0.8)
			linVZ     = float32(-0.6)
			omegaY    = float32(1.25) // rad/s (~2 full turns in 10 s)
		)
		plat := w.AddBody(physics3d.Body{
			Tag:       "platform",
			Shape:     physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 3.0, Y: platHalfY, Z: 3.0}}),
			Pos:       physics3d.Vec3{Y: -platHalfY},
			Kinematic: true,
		})

		// Stand off-center on the platform so rotation moves the character along
		// a circular arc around the platform pivot.
		initLocal := physics3d.Vec3{X: 1.5, Y: platHalfY, Z: 0.75}
		cc := physics3d.NewCharacterController(
			plat.Pos.Add(initLocal),
			0.3,
			1.8,
		)
		cc.ApplyPlatformYaw = applyYaw

		// Initial landing tick.
		res := cc.Move(w, physics3d.Vec3{}, step60)
		if !res.Grounded || res.GroundBody != plat {
			t.Fatalf("initial landing failed: grounded=%v body=%v", res.Grounded, res.GroundBody)
		}

		dtSec := float32(step60.Seconds())
		var totalYawDelta float32
		const totalSteps = 600 // 10 full seconds at 60 Hz
		for step := 1; step <= totalSteps; step++ {
			elapsed := float32(step) * dtSec
			plat.Pos = physics3d.Vec3{
				X: linVX * elapsed,
				Y: -platHalfY + linVY*elapsed,
				Z: linVZ * elapsed,
			}
			plat.Rot = physics3d.QuatFromAxisAngle(physics3d.Vec3{Y: 1}, omegaY*elapsed)
			w.Step(step60)

			res = cc.Move(w, physics3d.Vec3{}, step60)
			if !res.Grounded {
				t.Fatalf("step %d: detached from moving platform (pos=%v plat=%v)", step, res.Pos, plat.Pos)
			}
			if res.GroundBody != plat {
				t.Fatalf("step %d: GroundBody = %v, want platform", step, res.GroundBody)
			}
			if res.Crushed {
				t.Fatalf("step %d: unexpectedly reported Crushed on open platform", step)
			}

			// Verify character stayed locked to its initial local offset on the platform.
			curLocal := plat.Rot.Conjugate().RotateVec(res.Pos.Sub(plat.Pos))
			if !approxVec(curLocal, initLocal, 0.015) {
				t.Fatalf("step %d: drifted on platform: local=%v, want %v (world=%v plat=%v)",
					step, curLocal, initLocal, res.Pos, plat.Pos)
			}

			// Verify GroundVelocity matches linear + angular velocity at contact point.
			r := res.Pos.Sub(plat.Pos)
			wantVel := physics3d.Vec3{X: linVX, Y: linVY, Z: linVZ}.Add(
				physics3d.Vec3{Y: omegaY}.Cross(r),
			)
			if !approxVec(res.GroundVelocity, wantVel, 0.05) {
				t.Fatalf("step %d: GroundVelocity = %v, want ~%v", step, res.GroundVelocity, wantVel)
			}

			wantDYaw := omegaY * dtSec
			if !approx(res.GroundYawDelta, wantDYaw, 1e-4) {
				t.Fatalf("step %d: GroundYawDelta = %v, want %v", step, res.GroundYawDelta, wantDYaw)
			}
			totalYawDelta += res.GroundYawDelta
		}

		wantTotalYaw := omegaY * 10.0
		if !approx(totalYawDelta, wantTotalYaw, 0.02) {
			t.Fatalf("accumulated GroundYawDelta = %v, want %v", totalYawDelta, wantTotalYaw)
		}
		if applyYaw {
			if !approx(cc.Yaw, wantTotalYaw, 0.02) {
				t.Fatalf("cc.Yaw = %v, want %v", cc.Yaw, wantTotalYaw)
			}
		} else {
			if cc.Yaw != 0 {
				t.Fatalf("ApplyPlatformYaw=false should leave cc.Yaw at 0, got %v", cc.Yaw)
			}
		}
	}

	t.Run("ApplyPlatformYawTrue", func(t *testing.T) { run(t, true) })
	t.Run("ApplyPlatformYawFalse", func(t *testing.T) { run(t, false) })

	t.Run("FastDescendingElevatorStaysGrounded", func(t *testing.T) {
		w := physics3d.NewWorld()
		plat := w.AddBody(physics3d.Body{
			Shape:     physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 2, Y: 0.5, Z: 2}}),
			Pos:       physics3d.Vec3{Y: 20},
			Kinematic: true,
		})
		cc := physics3d.NewCharacterController(physics3d.Vec3{Y: 20.5}, 0.3, 1.8)
		if res := cc.Move(w, physics3d.Vec3{}, step60); !res.Grounded || res.GroundBody != plat {
			t.Fatalf("initial landing failed: %+v", res)
		}

		// Descend at -12 m/s (faster than 1-tick gravity acceleration).
		dtSec := float32(step60.Seconds())
		for step := 1; step <= 120; step++ {
			plat.Pos.Y = 20 - 12*float32(step)*dtSec
			res := cc.Move(w, physics3d.Vec3{}, step60)
			if !res.Grounded || res.GroundBody != plat {
				t.Fatalf("step %d: detached from fast-descending elevator (pos=%v platY=%v)", step, res.Pos, plat.Pos.Y)
			}
			if !approx(res.Pos.Y, plat.Pos.Y+0.5, 0.01) {
				t.Fatalf("step %d: feet Y = %v, want %v", step, res.Pos.Y, plat.Pos.Y+0.5)
			}
		}
	})
}

func TestCharacterControllerDynamicMovingPlatform(t *testing.T) {
	w := physics3d.NewWorld()
	w.Gravity = physics3d.Vec3{}

	// Dynamic barge gliding and spinning freely in zero gravity.
	bargeBody := physics3d.NewDynamicBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 3, Y: 0.5, Z: 3}}),
		physics3d.Vec3{Y: -0.5},
		50.0,
	)
	bargeBody.LinearDamping = 0
	bargeBody.AngularDamping = 0
	bargeBody.Vel = physics3d.Vec3{X: 2.0, Z: 1.0}
	bargeBody.AngVel = physics3d.Vec3{Y: 0.8}
	barge := w.AddBody(bargeBody)

	// Re-enable gravity for the character via a custom gravity scale or world gravity?
	// Keep downward gravity in the world and set barge.GravityScale = 0!
	w.Gravity = physics3d.Vec3{Y: -9.81}
	barge.SetGravityScale(0)

	initLocal := physics3d.Vec3{X: 1.2, Y: 0.5, Z: -0.6}
	cc := physics3d.NewCharacterController(barge.Pos.Add(initLocal), 0.3, 1.8)
	if res := cc.Move(w, physics3d.Vec3{}, step60); !res.Grounded || res.GroundBody != barge {
		t.Fatalf("character did not land on dynamic barge: %+v", res)
	}

	for step := 1; step <= 180; step++ {
		w.Step(step60)
		res := cc.Move(w, physics3d.Vec3{}, step60)
		if !res.Grounded || res.GroundBody != barge {
			t.Fatalf("step %d: lost dynamic barge ground: grounded=%v body=%v", step, res.Grounded, res.GroundBody)
		}
		curLocal := barge.Rot.Conjugate().RotateVec(res.Pos.Sub(barge.Pos))
		if !approxVec(curLocal, initLocal, 0.02) {
			t.Fatalf("step %d: drifted on dynamic barge: local=%v, want %v", step, curLocal, initLocal)
		}
		r := res.Pos.Sub(barge.Pos)
		wantVel := barge.Vel.Add(barge.AngVel.Cross(r))
		if !approxVec(res.GroundVelocity, wantVel, 0.05) {
			t.Fatalf("step %d: GroundVelocity = %v, want %v", step, res.GroundVelocity, wantVel)
		}
	}
	if !approx(cc.Yaw, 0.8*3.0, 0.03) {
		t.Fatalf("cc.Yaw after 3s on dynamic rotating barge = %v, want ~2.4", cc.Yaw)
	}
}

func TestCharacterControllerPlatformOnLeaveModes(t *testing.T) {
	runJump := func(mode physics3d.PlatformOnLeave, platVel physics3d.Vec3) (jumpPosAfterHalfSec physics3d.Vec3, peakY float32, velAfterJump physics3d.Vec3) {
		w := physics3d.NewWorld()
		plat := w.AddBody(physics3d.Body{
			Shape:     physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 3, Y: 0.5, Z: 3}}),
			Pos:       physics3d.Vec3{Y: -0.5},
			Kinematic: true,
		})
		cc := physics3d.NewCharacterController(physics3d.Vec3{Y: 0}, 0.3, 1.8)
		cc.PlatformOnLeave = mode

		dtSec := float32(step60.Seconds())
		// Ride for 10 steps to establish platform velocity.
		for i := 0; i < 10; i++ {
			if i > 0 {
				plat.Pos = plat.Pos.Add(platVel.Scale(dtSec))
			}
			cc.Move(w, physics3d.Vec3{}, step60)
		}

		// Jump upward on step 10.
		plat.Pos = plat.Pos.Add(platVel.Scale(dtSec))
		startX := cc.Pos.X
		res := cc.Move(w, physics3d.Vec3{Y: 6.0}, step60)
		velAfterJump = cc.Vel
		peakY = res.Pos.Y

		// Coast airborne for 29 more steps (0.5 s total) with zero wishMove.
		for i := 0; i < 29; i++ {
			plat.Pos = plat.Pos.Add(platVel.Scale(dtSec))
			res = cc.Move(w, physics3d.Vec3{}, step60)
			peakY = max(peakY, res.Pos.Y)
		}
		return physics3d.Vec3{X: cc.Pos.X - startX, Y: cc.Pos.Y, Z: cc.Pos.Z}, peakY, velAfterJump
	}

	t.Run("JumpHorizontalAndRisingPlatform", func(t *testing.T) {
		platVel := physics3d.Vec3{X: 4.0, Y: 2.0}
		dispAdd, peakAdd, velAdd := runJump(physics3d.PlatformLeaveAddVelocity, platVel)
		dispUp, peakUp, _ := runJump(physics3d.PlatformLeaveAddUpwardVelocity, platVel)
		dispNone, peakNone, velNone := runJump(physics3d.PlatformLeaveDoNothing, platVel)

		// AddVelocity keeps both horizontal (+4 m/s * 0.5 s = +2.0 m) and upward (+2 m/s) boost.
		if !approx(dispAdd.X, 2.0, 0.08) {
			t.Fatalf("AddVelocity horizontal travel = %v, want ~2.0 (vel=%v)", dispAdd.X, velAdd)
		}
		// AddUpwardVelocity matches AddVelocity when platform moves upward.
		if !approx(dispUp.X, dispAdd.X, 1e-4) || !approx(peakUp, peakAdd, 1e-4) {
			t.Fatalf("AddUpwardVelocity (%v, peak %v) != AddVelocity (%v, peak %v) on rising platform",
				dispUp, peakUp, dispAdd, peakAdd)
		}
		// DoNothing drops horizontal and vertical platform velocity.
		if !approx(dispNone.X, 0, 0.05) {
			t.Fatalf("DoNothing horizontal travel = %v, want ~0 (vel=%v)", dispNone.X, velNone)
		}
		if !(peakAdd > peakNone+0.5) {
			t.Fatalf("AddVelocity peakY (%v) should be significantly higher than DoNothing (%v)", peakAdd, peakNone)
		}
	})

	t.Run("JumpDescendingPlatformClampsDownwardOnlyInAddUpwardMode", func(t *testing.T) {
		platVel := physics3d.Vec3{X: 4.0, Y: -3.0}
		dispAdd, peakAdd, _ := runJump(physics3d.PlatformLeaveAddVelocity, platVel)
		dispUp, peakUp, _ := runJump(physics3d.PlatformLeaveAddUpwardVelocity, platVel)
		dispNone, peakNone, _ := runJump(physics3d.PlatformLeaveDoNothing, platVel)

		// AddVelocity keeps horizontal (+2.0 m) AND downward (-3 m/s), reducing jump height.
		if !approx(dispAdd.X, 2.0, 0.08) {
			t.Fatalf("AddVelocity horizontal travel = %v, want ~2.0", dispAdd.X)
		}
		// AddUpwardVelocity keeps horizontal (+2.0 m) but ignores downward (-3 m/s), matching DoNothing's peakY!
		if !approx(dispUp.X, 2.0, 0.08) {
			t.Fatalf("AddUpwardVelocity horizontal travel = %v, want ~2.0", dispUp.X)
		}
		if !(peakUp > peakAdd+0.5) {
			t.Fatalf("AddUpwardVelocity peakY (%v) should exceed AddVelocity (%v) on descending platform", peakUp, peakAdd)
		}
		if !approx(peakUp, peakNone, 0.05) {
			t.Fatalf("AddUpwardVelocity peakY (%v) should match DoNothing (%v) on descending platform", peakUp, peakNone)
		}
		if !approx(dispNone.X, 0, 0.05) {
			t.Fatalf("DoNothing horizontal travel = %v, want ~0", dispNone.X)
		}
	})

	t.Run("WalkOffMovingPlatform", func(t *testing.T) {
		runWalkOff := func(mode physics3d.PlatformOnLeave) (float32, float32) {
			w := physics3d.NewWorld()
			plat := w.AddBody(physics3d.Body{
				Shape:     physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1.0, Y: 0.5, Z: 1.0}}),
				Pos:       physics3d.Vec3{Y: -0.5},
				Kinematic: true,
			})
			cc := physics3d.NewCharacterController(physics3d.Vec3{X: 0.7, Y: 0}, 0.3, 1.8)
			cc.PlatformOnLeave = mode
			dtSec := float32(step60.Seconds())
			platVel := physics3d.Vec3{Z: 5.0}

			// Establish ground on moving platform.
			for i := 0; i < 4; i++ {
				if i > 0 {
					plat.Pos = plat.Pos.Add(platVel.Scale(dtSec))
				}
				cc.Move(w, physics3d.Vec3{}, step60)
			}

			// Walk off the +X edge while platform moves along +Z.
			leftZ := float32(0)
			left := false
			for i := 0; i < 40; i++ {
				plat.Pos = plat.Pos.Add(platVel.Scale(dtSec))
				wish := physics3d.Vec3{}
				if !left {
					wish.X = 3.0
				}
				res := cc.Move(w, wish, step60)
				if !left && !res.Grounded {
					left = true
					leftZ = res.Pos.Z
				}
			}
			if !left {
				t.Fatalf("mode %v: character never walked off platform", mode)
			}
			return cc.Pos.Z - leftZ, cc.Vel.Z
		}

		dzAdd, vzAdd := runWalkOff(physics3d.PlatformLeaveAddVelocity)
		dzNone, vzNone := runWalkOff(physics3d.PlatformLeaveDoNothing)

		if !(dzAdd >= 1.5) || !approx(vzAdd, 5.0, 0.2) {
			t.Fatalf("AddVelocity walk-off failed: dz=%v vz=%v, want dz>1.5 vz~5.0", dzAdd, vzAdd)
		}
		if !(math.Abs(float64(dzNone)) <= 0.1) || !(math.Abs(float64(vzNone)) <= 0.1) {
			t.Fatalf("DoNothing walk-off kept velocity: dz=%v vz=%v, want ~0", dzNone, vzNone)
		}
	})

	t.Run("JumpViaDirectVelYMatchesWishMoveY", func(t *testing.T) {
		platVel := physics3d.Vec3{X: 4.0, Y: 2.0}
		for _, mode := range []physics3d.PlatformOnLeave{
			physics3d.PlatformLeaveAddVelocity,
			physics3d.PlatformLeaveAddUpwardVelocity,
			physics3d.PlatformLeaveDoNothing,
		} {
			dispWish, peakWish, velWish := runJump(mode, platVel)

			w := physics3d.NewWorld()
			plat := w.AddBody(physics3d.Body{
				Shape:     physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 3, Y: 0.5, Z: 3}}),
				Pos:       physics3d.Vec3{Y: -0.5},
				Kinematic: true,
			})
			cc := physics3d.NewCharacterController(physics3d.Vec3{Y: 0}, 0.3, 1.8)
			cc.PlatformOnLeave = mode

			dtSec := float32(step60.Seconds())
			for i := 0; i < 10; i++ {
				if i > 0 {
					plat.Pos = plat.Pos.Add(platVel.Scale(dtSec))
				}
				cc.Move(w, physics3d.Vec3{}, step60)
			}

			// Jump by setting cc.Vel.Y directly with wishMove.Y == 0.
			plat.Pos = plat.Pos.Add(platVel.Scale(dtSec))
			startX := cc.Pos.X
			cc.Vel.Y = 6.0
			res := cc.Move(w, physics3d.Vec3{}, step60)
			velDirect := cc.Vel
			peakDirect := res.Pos.Y
			for i := 0; i < 29; i++ {
				plat.Pos = plat.Pos.Add(platVel.Scale(dtSec))
				res = cc.Move(w, physics3d.Vec3{}, step60)
				peakDirect = max(peakDirect, res.Pos.Y)
			}
			dispDirect := physics3d.Vec3{X: cc.Pos.X - startX, Y: cc.Pos.Y, Z: cc.Pos.Z}

			if dispDirect != dispWish || peakDirect != peakWish || velDirect != velWish {
				t.Fatalf("mode %v: direct Vel.Y jump diverged from wishMove.Y:\ndirect: disp=%v peak=%v vel=%v\nwish:   disp=%v peak=%v vel=%v",
					mode, dispDirect, peakDirect, velDirect, dispWish, peakWish, velWish)
			}
		}
	})
}

func TestCharacterControllerKinematicWallPush(t *testing.T) {
	t.Run("SlidingWallPushesStationaryAndResistingCharacter", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.BoxFromMinMax(physics3d.Vec3{X: -10, Y: -1, Z: -5}, physics3d.Vec3{X: 20, Y: 0, Z: 5})),
			physics3d.Vec3{},
		))
		// Thin kinematic sliding door (thickness 0.16 m) moving at 6 m/s (0.1 m/step).
		doorHalfX := float32(0.08)
		door := w.AddBody(physics3d.Body{
			Tag:       "door",
			Shape:     physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: doorHalfX, Y: 1.5, Z: 3.0}}),
			Pos:       physics3d.Vec3{X: -1.5, Y: 1.5, Z: 0},
			Kinematic: true,
		})

		cc := physics3d.NewCharacterController(physics3d.Vec3{X: 0, Y: 0, Z: 0}, 0.3, 1.8)
		// Initial tick records kinematic pose and grounds character.
		cc.Move(w, physics3d.Vec3{}, step60)

		dtSec := float32(step60.Seconds())
		sawWall := false
		for step := 1; step <= 60; step++ {
			door.Pos.X += 6.0 * dtSec
			// For the second half, character resists by walking back toward the door.
			wish := physics3d.Vec3{}
			if step > 30 {
				wish.X = -2.0
			}
			res := cc.Move(w, wish, step60)
			if res.OnWall {
				sawWall = true
			}
			if res.Crushed {
				t.Fatalf("step %d: open-floor sliding door should not set Crushed", step)
			}
			// Character must stay ahead of the door's front (+X) face without tunneling through.
			doorFront := door.Pos.X + doorHalfX
			if !(cc.Pos.X >= doorFront+cc.Radius-0.01) {
				t.Fatalf("step %d: door passed through character: charX=%v doorFront=%v (want >= %v)",
					step, cc.Pos.X, doorFront, doorFront+cc.Radius)
			}
			if ct := physics3d.TestShapes(cc.Shape(), door.WorldShape()); ct.Hit && !(ct.Depth <= 2e-3) {
				t.Fatalf("step %d: capsule penetrated sliding door by %v", step, ct.Depth)
			}
		}
		if !sawWall {
			t.Fatal("expected OnWall while pushed by sliding kinematic door")
		}
		if !cc.Grounded {
			t.Fatalf("character should stay grounded on floor while pushed: pos=%v", cc.Pos)
		}
	})

	t.Run("SlidingWallDeflectsAlongAngledStaticWallWithoutCrush", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.BoxFromMinMax(physics3d.Vec3{X: -10, Y: -1, Z: -10}, physics3d.Vec3{X: 10, Y: 0, Z: 10})),
			physics3d.Vec3{},
		))
		// 45-degree static guide wall deflecting +X motion toward +Z.
		guide := physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.2, Y: 2, Z: 5}}),
			physics3d.Vec3{X: 1.5, Y: 2, Z: 0},
		)
		guide.Rot = physics3d.QuatFromAxisAngle(physics3d.Vec3{Y: 1}, math.Pi/4)
		w.AddBody(guide)

		pusher := w.AddBody(physics3d.Body{
			Shape:     physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 2, Z: 4}}),
			Pos:       physics3d.Vec3{X: -1.5, Y: 2, Z: 0},
			Kinematic: true,
		})
		cc := physics3d.NewCharacterController(physics3d.Vec3{}, 0.3, 1.8)
		cc.Move(w, physics3d.Vec3{}, step60)

		dtSec := float32(step60.Seconds())
		for step := 1; step <= 60; step++ {
			pusher.Pos.X += 2.0 * dtSec
			res := cc.Move(w, physics3d.Vec3{}, step60)
			if res.Crushed {
				t.Fatalf("step %d: deflecting 45-degree wall falsely triggered Crushed (pos=%v)", step, res.Pos)
			}
		}
		if !(cc.Pos.Z >= 0.3) {
			t.Fatalf("expected angled guide wall to deflect character in +Z, got pos=%v", cc.Pos)
		}
	})
}

func TestCharacterControllerCrusher(t *testing.T) {
	t.Run("HorizontalOpposingKinematicWalls", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.BoxFromMinMax(physics3d.Vec3{X: -10, Y: -1, Z: -5}, physics3d.Vec3{X: 10, Y: 0, Z: 5})),
			physics3d.Vec3{},
		))
		leftWall := w.AddBody(physics3d.Body{
			Shape:     physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 2, Z: 3}}),
			Pos:       physics3d.Vec3{X: -1.5, Y: 2, Z: 0},
			Kinematic: true,
		})
		rightWall := w.AddBody(physics3d.Body{
			Shape:     physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 2, Z: 3}}),
			Pos:       physics3d.Vec3{X: 1.5, Y: 2, Z: 0},
			Kinematic: true,
		})

		cc := physics3d.NewCharacterController(physics3d.Vec3{X: 0, Y: 0, Z: 0}, 0.3, 1.8)
		if res := cc.Move(w, physics3d.Vec3{}, step60); res.Crushed {
			t.Fatal("should not be crushed with wide gap")
		}

		dtSec := float32(step60.Seconds())
		crushedAtStep := -1
		for step := 1; step <= 60; step++ {
			leftWall.Pos.X += 1.5 * dtSec
			rightWall.Pos.X -= 1.5 * dtSec
			res := cc.Move(w, physics3d.Vec3{}, step60)
			gap := (rightWall.Pos.X - 0.5) - (leftWall.Pos.X + 0.5)
			if !(gap <= 2*cc.Radius+0.02) && res.Crushed {
				t.Fatalf("step %d: crushed prematurely at gap=%v (diameter=%v)", step, gap, 2*cc.Radius)
			}
			if res.Crushed && crushedAtStep < 0 {
				crushedAtStep = step
			}
		}
		if crushedAtStep < 0 {
			t.Fatal("expected Crushed=true when two opposing kinematic walls close past capsule diameter")
		}

		// Re-open the crusher: Crushed must clear once gap exceeds capsule diameter.
		leftWall.Pos.X = -1.5
		rightWall.Pos.X = 1.5
		res := cc.Move(w, physics3d.Vec3{}, step60)
		if res.Crushed || cc.Crushed {
			t.Fatal("expected Crushed=false after crusher walls retract")
		}
	})

	t.Run("VerticalRisingElevatorIntoStaticCeiling", func(t *testing.T) {
		w := physics3d.NewWorld()
		// Static ceiling with bottom face at Y = 2.4.
		w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.BoxFromMinMax(physics3d.Vec3{X: -5, Y: 2.4, Z: -5}, physics3d.Vec3{X: 5, Y: 3.4, Z: 5})),
			physics3d.Vec3{},
		))
		lift := w.AddBody(physics3d.Body{
			Shape:     physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 2, Y: 0.5, Z: 2}}),
			Pos:       physics3d.Vec3{Y: -0.5},
			Kinematic: true,
		})

		cc := physics3d.NewCharacterController(physics3d.Vec3{Y: 0}, 0.3, 1.8)
		cc.Move(w, physics3d.Vec3{}, step60)

		dtSec := float32(step60.Seconds())
		crushed := false
		for step := 1; step <= 60; step++ {
			lift.Pos.Y += 1.5 * dtSec
			res := cc.Move(w, physics3d.Vec3{}, step60)
			if res.Crushed {
				crushed = true
				break
			}
		}
		if !crushed {
			t.Fatalf("expected Crushed=true when rising elevator squeezes character into ceiling (pos=%v liftTop=%v)", cc.Pos, lift.Pos.Y+0.5)
		}
	})

	t.Run("VerticalDescendingCeilingOntoStaticFloor", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.BoxFromMinMax(physics3d.Vec3{X: -5, Y: -1, Z: -5}, physics3d.Vec3{X: 5, Y: 0, Z: 5})),
			physics3d.Vec3{},
		))
		press := w.AddBody(physics3d.Body{
			Shape:     physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 2, Y: 0.5, Z: 2}}),
			Pos:       physics3d.Vec3{Y: 2.7}, // bottom at 2.2
			Kinematic: true,
		})

		cc := physics3d.NewCharacterController(physics3d.Vec3{Y: 0}, 0.3, 1.8)
		cc.Move(w, physics3d.Vec3{}, step60)

		dtSec := float32(step60.Seconds())
		crushed := false
		for step := 1; step <= 60; step++ {
			press.Pos.Y -= 1.5 * dtSec
			res := cc.Move(w, physics3d.Vec3{}, step60)
			if res.Crushed {
				crushed = true
				break
			}
		}
		if !crushed {
			t.Fatalf("expected Crushed=true when descending ceiling squeezes character onto floor (pos=%v pressBottom=%v)", cc.Pos, press.Pos.Y-0.5)
		}
	})
}

func TestCharacterControllerMovingPlatformDeterminism(t *testing.T) {
	type slideColRecord struct {
		bodyID    int
		point     physics3d.Vec3
		normal    physics3d.Vec3
		depth     float32
		remainder physics3d.Vec3
	}
	type stepRecord struct {
		res          physics3d.MoveResult
		cols         []slideColRecord
		vel          physics3d.Vec3
		yaw          float32
		groundBodyID int
	}

	simulate := func() []stepRecord {
		w := physics3d.NewWorld()
		plat := w.AddBody(physics3d.Body{
			Shape:     physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 3, Y: 0.5, Z: 3}}),
			Pos:       physics3d.Vec3{Y: -0.5},
			Kinematic: true,
		})
		wall := w.AddBody(physics3d.Body{
			Shape:     physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.4, Y: 2.0, Z: 3.0}}),
			Pos:       physics3d.Vec3{X: -3.0, Y: 2.0, Z: 0},
			Kinematic: true,
		})
		stopWall := w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.4, Y: 2.0, Z: 3.0}}),
			physics3d.Vec3{X: 5.5, Y: 2.0, Z: 0},
		))
		_ = stopWall

		cc := physics3d.NewCharacterController(physics3d.Vec3{X: 1.0, Y: 0, Z: 0.5}, 0.3, 1.8)
		dtSec := float32(step60.Seconds())

		out := make([]stepRecord, 0, 180)
		for step := 0; step < 180; step++ {
			elapsed := float32(step) * dtSec
			plat.Pos = physics3d.Vec3{X: 0.8 * elapsed, Y: -0.5 + 0.3*elapsed, Z: 0.2 * elapsed}
			plat.Rot = physics3d.QuatFromAxisAngle(physics3d.Vec3{Y: 1}, 0.9*elapsed)
			if step >= 90 {
				wall.Pos.X += 3.0 * dtSec
			}
			w.Step(step60)

			wish := physics3d.Vec3{}
			if step == 60 {
				wish.Y = 5.0
			} else if step >= 20 && step < 40 {
				wish.X = 1.0
			}
			res := cc.Move(w, wish, step60)
			gid := 0
			if res.GroundBody != nil {
				gid = res.GroundBody.ID
			}
			cols := make([]slideColRecord, len(res.SlideCollisions))
			for ci, sc := range res.SlideCollisions {
				cid := 0
				if sc.Body != nil {
					cid = sc.Body.ID
				}
				cols[ci] = slideColRecord{
					bodyID:    cid,
					point:     sc.Point,
					normal:    sc.Normal,
					depth:     sc.Depth,
					remainder: sc.Remainder,
				}
			}
			resCopy := res
			resCopy.GroundBody = nil // compare via stable ID
			resCopy.SlideCollisions = nil
			out = append(out, stepRecord{
				res:          resCopy,
				cols:         cols,
				vel:          cc.Vel,
				yaw:          cc.Yaw,
				groundBodyID: gid,
			})
		}
		return out
	}

	run1 := simulate()
	run2 := simulate()
	for i := range run1 {
		a, b := run1[i], run2[i]
		sameCols := len(a.cols) == len(b.cols)
		for ci := 0; sameCols && ci < len(a.cols); ci++ {
			if a.cols[ci] != b.cols[ci] {
				sameCols = false
			}
		}
		if a.res.Pos != b.res.Pos ||
			a.res.Grounded != b.res.Grounded ||
			a.res.GroundNormal != b.res.GroundNormal ||
			a.res.GroundVelocity != b.res.GroundVelocity ||
			a.res.GroundYawDelta != b.res.GroundYawDelta ||
			a.res.OnWall != b.res.OnWall ||
			a.res.OnCeiling != b.res.OnCeiling ||
			a.res.SteppedUp != b.res.SteppedUp ||
			a.res.Crushed != b.res.Crushed ||
			a.res.SubmergedFraction != b.res.SubmergedFraction ||
			a.res.InFluid != b.res.InFluid ||
			a.res.FluidVelocity != b.res.FluidVelocity ||
			a.vel != b.vel ||
			a.yaw != b.yaw ||
			a.groundBodyID != b.groundBodyID ||
			!sameCols {
			t.Fatalf("step %d diverged:\nrun1=%+v\nrun2=%+v", i, a, b)
		}
	}
}

func TestCharacterControllerCrouchResizeClearance(t *testing.T) {
	t.Run("BlockedUnderLowCeilingThenSucceedsOnceClear", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.BoxFromMinMax(physics3d.Vec3{X: -5, Y: -1, Z: -5}, physics3d.Vec3{X: 10, Y: 0, Z: 5})),
			physics3d.Vec3{},
		))
		// Low ceiling at Y = 1.4 spanning X in [-2, 2].
		w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.BoxFromMinMax(physics3d.Vec3{X: -2, Y: 1.4, Z: -3}, physics3d.Vec3{X: 2, Y: 2.4, Z: 3})),
			physics3d.Vec3{},
		))

		cc := physics3d.NewCharacterController(physics3d.Vec3{X: 0, Y: 0, Z: 0}, 0.3, 1.0)
		cc.Move(w, physics3d.Vec3{}, step60)

		if cc.CanResize(w, 0.3, 1.8) {
			t.Fatal("CanResize returned true beneath a 1.4 m ceiling for 1.8 m height")
		}
		if cc.TryResize(w, 0.3, 1.8) {
			t.Fatal("TryResize succeeded beneath a 1.4 m ceiling")
		}
		if cc.Radius != 0.3 || cc.Height != 1.0 {
			t.Fatalf("failed TryResize mutated dimensions: radius=%v height=%v", cc.Radius, cc.Height)
		}

		// Walk crouched past X = 2.6 into the open area.
		for range 75 {
			cc.Move(w, physics3d.Vec3{X: 2.5}, step60)
		}
		if !(cc.Pos.X >= 2.5) {
			t.Fatalf("expected crouched character to clear low ceiling, got Pos=%v", cc.Pos)
		}

		if !cc.CanResize(w, 0.3, 1.8) {
			t.Fatalf("CanResize returned false in open area at Pos=%v", cc.Pos)
		}
		if !cc.TryResize(w, 0.3, 1.8) {
			t.Fatalf("TryResize failed in open area at Pos=%v", cc.Pos)
		}
		if cc.Radius != 0.3 || cc.Height != 1.8 {
			t.Fatalf("TryResize did not update dimensions: radius=%v height=%v", cc.Radius, cc.Height)
		}
		// Shrinking back to crouch succeeds cleanly.
		if !cc.TryResize(w, 0.3, 1.0) || cc.Height != 1.0 {
			t.Fatalf("crouch TryResize failed: height=%v", cc.Height)
		}
	})

	t.Run("BlockedBySideWallsAndHonorsFilters", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.BoxFromMinMax(physics3d.Vec3{X: -5, Y: -1, Z: -5}, physics3d.Vec3{X: 5, Y: 0, Z: 5})),
			physics3d.Vec3{},
		))
		// Narrow corridor with walls at X = -0.45 and X = +0.45 (total width 0.9 m).
		w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.BoxFromMinMax(physics3d.Vec3{X: -1.5, Y: 0, Z: -3}, physics3d.Vec3{X: -0.45, Y: 3, Z: 3})),
			physics3d.Vec3{},
		))
		w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.BoxFromMinMax(physics3d.Vec3{X: 0.45, Y: 0, Z: -3}, physics3d.Vec3{X: 1.5, Y: 3, Z: 3})),
			physics3d.Vec3{},
		))
		// Trigger overhead must not block resize.
		trig := physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.BoxFromMinMax(physics3d.Vec3{X: -1, Y: 1.2, Z: -1}, physics3d.Vec3{X: 1, Y: 2.0, Z: 1})),
			physics3d.Vec3{},
		)
		trig.IsTrigger = true
		w.AddBody(trig)

		cc := physics3d.NewCharacterController(physics3d.Vec3{Y: 0}, 0.3, 1.0)
		if cc.TryResize(w, 0.55, 1.8) {
			t.Fatal("TryResize should fail when widening past corridor walls")
		}
		if !cc.TryResize(w, 0.4, 1.8) || cc.Radius != 0.4 || cc.Height != 1.8 {
			t.Fatalf("TryResize should succeed within corridor and ignore trigger: radius=%v height=%v", cc.Radius, cc.Height)
		}

		// Invalid dimensions return false and leave dimensions intact.
		nan := float32(math.NaN())
		inf := float32(math.Inf(1))
		for _, tc := range [][2]float32{{0, 1.8}, {-0.3, 1.8}, {0.3, 0}, {nan, 1.8}, {0.3, inf}} {
			if cc.CanResize(w, tc[0], tc[1]) || cc.TryResize(w, tc[0], tc[1]) {
				t.Fatalf("expected invalid resize (%v, %v) to fail", tc[0], tc[1])
			}
		}
		if cc.Radius != 0.4 || cc.Height != 1.8 {
			t.Fatalf("invalid TryResize modified state: radius=%v height=%v", cc.Radius, cc.Height)
		}
		// Height < 2*Radius clamps to 2*Radius.
		if !cc.TryResize(w, 0.3, 0.2) || !approx(cc.Height, 0.6, 1e-5) {
			t.Fatalf("expected height clamped to 2*radius=0.6, got %v", cc.Height)
		}
	})
}

func TestCharacterControllerMassAwarePushAndDynamicFloorWeight(t *testing.T) {
	t.Run("DynamicSeesawTiltsUnderCharacterWeight", func(t *testing.T) {
		runSeesaw := func(charMass float32) (plankAngle float32, charDrop float32) {
			w := physics3d.NewWorld()
			anchor := w.AddBody(physics3d.NewStaticBody(
				physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.2, Y: 0.2, Z: 0.2}}),
				physics3d.Vec3{Y: 1.0},
			))
			plankDef := physics3d.NewDynamicBody(
				physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 2.5, Y: 0.1, Z: 0.6}}),
				physics3d.Vec3{Y: 1.0},
				20,
			)
			plankDef.AllowSleep = false
			plank := w.AddBody(plankDef)
			w.IgnoreCollision(anchor, plank)
			hinge := physics3d.NewHingeJoint(anchor, plank, physics3d.Vec3{}, physics3d.Vec3{}, physics3d.Vec3{Z: 1})
			w.AddJoint(hinge)

			startY := float32(1.1)
			cc := physics3d.NewCharacterController(physics3d.Vec3{X: 1.8, Y: startY, Z: 0}, 0.3, 1.8)
			cc.Mass = charMass
			for range 60 {
				cc.Move(w, physics3d.Vec3{}, step60)
				w.Step(step60)
			}
			return hinge.Angle(), startY - cc.Pos.Y
		}

		loadedAngle, loadedDrop := runSeesaw(70)
		if !(loadedAngle < -0.15) || !(loadedDrop >= 0.2) {
			t.Fatalf("expected 70 kg character to tilt seesaw right arm downward: angle=%v rad drop=%v m", loadedAngle, loadedDrop)
		}
		masslessAngle, _ := runSeesaw(0)
		if !(math.Abs(float64(masslessAngle)) <= 0.02) {
			t.Fatalf("expected massless character to leave balanced seesaw level, got angle=%v", masslessAngle)
		}
	})

	t.Run("DynamicBuoyantRaftSinksUnderCharacterWeight", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 20, Y: 1, Z: 20}}),
			physics3d.Vec3{Y: -6},
		))
		water := physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 20, Y: 2.5, Z: 20}}),
			physics3d.Vec3{Y: -2.5}, // water spans Y in [-5, 0]
		)
		water.IsTrigger = true
		water.Area = physics3d.AreaSettings{
			FluidDensity:     1000,
			FluidLinearDrag:  6.0,
			FluidAngularDrag: 4.0,
		}
		w.AddBody(water)

		// 2x0.5x2 m raft (volume 2 m^3), mass 400 kg -> 20% submerged -> bottom at -0.10, center at +0.15.
		raftDef := physics3d.NewDynamicBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1.0, Y: 0.25, Z: 1.0}}),
			physics3d.Vec3{Y: 0.15},
			400,
		)
		raftDef.LockRotation = true
		raftDef.LinearDamping = 0
		raft := w.AddBody(raftDef)

		for range 180 {
			w.Step(step60)
		}
		emptyY := raft.Pos.Y

		// 200 kg rider increases total weight from 400 kg to 600 kg (30% submerged -> ~0.05 m deeper).
		cc := physics3d.NewCharacterController(physics3d.Vec3{Y: raft.Pos.Y + 0.25}, 0.3, 1.8)
		cc.Mass = 200
		for range 240 {
			cc.Move(w, physics3d.Vec3{}, step60)
			w.Step(step60)
		}
		if !cc.Grounded || cc.GroundBody != raft {
			t.Fatalf("expected character to stay grounded on buoyant raft: grounded=%v body=%v", cc.Grounded, cc.GroundBody)
		}
		sink := emptyY - raft.Pos.Y
		if !(sink >= 0.035) || !(sink <= 0.075) {
			t.Fatalf("raft sank by %v m under 200 kg rider, want ~0.05 m (emptyY=%v loadedY=%v)", sink, emptyY, raft.Pos.Y)
		}
	})

	t.Run("ContactPointPushTipsTallCrateAndRespectsMassAndMaxPushForce", func(t *testing.T) {
		// 1. Tall narrow crate pushed near its top tips forward via ApplyImpulseAtPoint.
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.BoxFromMinMax(physics3d.Vec3{X: -10, Y: -1, Z: -10}, physics3d.Vec3{X: 10, Y: 0, Z: 10})),
			physics3d.Vec3{},
		))
		// Ledge at Y = 1.1 so character hits the top half of the 2 m tall crate (COM at Y = 1.0).
		w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.BoxFromMinMax(physics3d.Vec3{X: -5, Y: 0, Z: -2}, physics3d.Vec3{X: 1.0, Y: 1.1, Z: 2})),
			physics3d.Vec3{},
		))
		crate := w.AddBody(physics3d.NewDynamicBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.2, Y: 1.0, Z: 0.2}}),
			physics3d.Vec3{X: 1.5, Y: 1.0, Z: 0},
			8,
		))
		cc := physics3d.NewCharacterController(physics3d.Vec3{X: 0.5, Y: 1.1, Z: 0}, 0.3, 1.8)
		cc.Mass = 70
		cc.MaxPushForce = 200

		maxAbsAngVelZ := float32(0)
		for range 45 {
			cc.Move(w, physics3d.Vec3{X: 3.0}, step60)
			w.Step(step60)
			if av := float32(math.Abs(float64(crate.AngVel.Z))); math.IsNaN(float64(av)) || av > maxAbsAngVelZ {
				maxAbsAngVelZ = av
			}
		}
		if !(maxAbsAngVelZ >= 0.5) {
			t.Fatalf("expected contact-point push on top of tall crate to impart tipping torque, max |AngVel.Z|=%v", maxAbsAngVelZ)
		}
		tilt := crate.Rot.AngleTo(physics3d.QuatIdentity())
		if !(tilt >= 0.15) {
			t.Fatalf("expected tall crate to tip visibly, angle=%v rad", tilt)
		}

		// 2. Mass awareness: under identical MaxPushForce, a light crate moves much
		// further than a very heavy crate without overshooting the character's walk speed.
		pushCrate := func(crateMass float32) (dispX, maxVelX float32) {
			pw := physics3d.NewWorld()
			pw.AddBody(physics3d.NewStaticBody(
				physics3d.BoxShape(physics3d.BoxFromMinMax(physics3d.Vec3{X: -10, Y: -1, Z: -10}, physics3d.Vec3{X: 20, Y: 0, Z: 10})),
				physics3d.Vec3{},
			))
			bDef := physics3d.NewDynamicBody(
				physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
				physics3d.Vec3{X: 1.5, Y: 0.5, Z: 0},
				crateMass,
			)
			bDef.Friction = 0.05
			b := pw.AddBody(bDef)
			c := physics3d.NewCharacterController(physics3d.Vec3{X: 0, Y: 0, Z: 0}, 0.3, 1.8)
			c.StepHeight = 0.2
			c.Mass = 70
			c.MaxPushForce = 120
			for range 60 {
				c.Move(pw, physics3d.Vec3{X: 2.0}, step60)
				pw.Step(step60)
				maxVelX = max(maxVelX, b.Vel.X)
			}
			return b.Pos.X - 1.5, maxVelX
		}
		lightDisp, lightMaxV := pushCrate(2)
		heavyDisp, _ := pushCrate(500)
		if !(lightDisp > heavyDisp*4) || !(lightDisp >= 0.4) {
			t.Fatalf("expected light crate (%v m) to move far more than heavy crate (%v m)", lightDisp, heavyDisp)
		}
		if !(lightMaxV <= 2.6) {
			t.Fatalf("expected approach-velocity-aware push to avoid launching light crate past walk speed (2 m/s), got maxVelX=%v", lightMaxV)
		}
	})
}

func TestCharacterControllerFluidBuoyancyAndSwimmingState(t *testing.T) {
	t.Run("BuoyantCharacterFloatsAndReportsFluidState", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 30, Y: 1, Z: 30}}),
			physics3d.Vec3{Y: -6}, // pool floor top at Y = -5
		))
		water := physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 30, Y: 2.5, Z: 30}}),
			physics3d.Vec3{Y: -2.5}, // water spans Y in [-5, 0]
		)
		water.IsTrigger = true
		water.Area = physics3d.AreaSettings{
			FluidDensity:     1000,
			FluidLinearDrag:  6.0,
			FluidAngularDrag: 2.0,
			FluidVelocity:    physics3d.Vec3{X: 2.0, Z: -1.0},
		}
		w.AddBody(water)

		// Capsule r=0.3, h=1.8 has volume pi*0.09*1.2 + (4/3)*pi*0.027 ≈ 0.45239 m^3.
		// At Mass = 226.2 kg (implicit density 500 kg/m^3), equilibrium submerged fraction is 0.50 (Pos.Y = -0.90).
		cc := physics3d.NewCharacterController(physics3d.Vec3{Y: 0.5}, 0.3, 1.8)
		cc.Mass = 226.2

		// Before entering water: not in fluid.
		first := cc.Move(w, physics3d.Vec3{}, step60)
		if first.InFluid || first.SubmergedFraction != 0 || first.FluidVelocity != (physics3d.Vec3{}) {
			t.Fatalf("expected dry character above water, got inFluid=%v sub=%v fvel=%v", first.InFluid, first.SubmergedFraction, first.FluidVelocity)
		}

		var res physics3d.MoveResult
		for range 360 {
			res = cc.Move(w, physics3d.Vec3{}, step60)
		}
		if !res.InFluid || !cc.InFluid {
			t.Fatalf("expected character to report InFluid=true in water: res=%v cc=%v", res.InFluid, cc.InFluid)
		}
		if !approx(res.SubmergedFraction, 0.5, 0.05) {
			t.Fatalf("SubmergedFraction = %v, want ~0.50 (Pos=%v)", res.SubmergedFraction, res.Pos)
		}
		if !approx(res.Pos.Y, -0.9, 0.1) || res.Grounded {
			t.Fatalf("expected buoyant character to float near Y=-0.9 without grounding, got Pos=%v Grounded=%v", res.Pos, res.Grounded)
		}
		if !approxVec(res.FluidVelocity, physics3d.Vec3{X: 2.0, Z: -1.0}, 1e-4) {
			t.Fatalf("FluidVelocity = %v, want (2, 0, -1)", res.FluidVelocity)
		}
		if !(res.Pos.X >= 3.0) || !(res.Pos.Z <= -1.5) {
			t.Fatalf("expected water current to carry floating character in (+X, -Z), got Pos=%v", res.Pos)
		}
	})

	t.Run("DenseCharacterSinksAndZeroDragStillReportsFluidVelocity", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 20, Y: 1, Z: 20}}),
			physics3d.Vec3{Y: -6}, // floor top at Y = -5
		))
		water := physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 20, Y: 2.5, Z: 20}}),
			physics3d.Vec3{Y: -2.5}, // Y in [-5, 0]
		)
		water.IsTrigger = true
		water.Area = physics3d.AreaSettings{
			FluidDensity:  1000,
			FluidVelocity: physics3d.Vec3{X: 3.0},
		}
		w.AddBody(water)

		heavy := physics3d.NewCharacterController(physics3d.Vec3{Y: -1.8}, 0.3, 1.8)
		heavy.Mass = 800 // denser than water (~1768 kg/m^3) -> sinks to pool floor

		var res physics3d.MoveResult
		for range 180 {
			res = heavy.Move(w, physics3d.Vec3{}, step60)
		}
		if !res.InFluid || !approx(res.SubmergedFraction, 1.0, 1e-4) {
			t.Fatalf("expected fully submerged dense character: inFluid=%v sub=%v", res.InFluid, res.SubmergedFraction)
		}
		if !res.Grounded || !approx(res.Pos.Y, -5.0, 0.05) {
			t.Fatalf("expected dense character to sink to pool floor Y=-5, got Pos=%v Grounded=%v", res.Pos, res.Grounded)
		}
		if !approxVec(res.FluidVelocity, physics3d.Vec3{X: 3.0}, 1e-4) {
			t.Fatalf("FluidVelocity with zero drag = %v, want (3, 0, 0)", res.FluidVelocity)
		}
	})

	t.Run("DefaultCharacterStandsOnFloorInShallowFluid", func(t *testing.T) {
		// A 70 kg default capsule (~155 kg/m^3) floated off the floor of any fluid area, so NewCharacterController leaves Mass at 0 and buoyancy is opt-in.
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.BoxFromMinMax(physics3d.Vec3{X: -20, Y: -1, Z: -20}, physics3d.Vec3{X: 20, Y: 0, Z: 20})),
			physics3d.Vec3{},
		))
		water := physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.BoxFromMinMax(physics3d.Vec3{X: -20, Y: 0, Z: -20}, physics3d.Vec3{X: 20, Y: 0.6, Z: 20})),
			physics3d.Vec3{},
		)
		water.IsTrigger = true
		water.Area = physics3d.AreaSettings{FluidDensity: 1000, FluidLinearDrag: 2.0}
		w.AddBody(water)

		cc := physics3d.NewCharacterController(physics3d.Vec3{}, 0.3, 1.8)
		if cc.Mass != 0 {
			t.Errorf("NewCharacterController Mass = %v, want 0", cc.Mass)
		}
		var res physics3d.MoveResult
		for range 300 {
			res = cc.Move(w, physics3d.Vec3{}, step60)
		}
		if !res.InFluid || !(res.SubmergedFraction > 0) {
			t.Fatalf("expected character to wade in shallow water: inFluid=%v sub=%v", res.InFluid, res.SubmergedFraction)
		}
		if !res.Grounded || !approx(res.Pos.Y, 0, 0.02) {
			t.Fatalf("expected default character to stand on the floor in 0.6 m of water, got Pos=%v Grounded=%v", res.Pos, res.Grounded)
		}

		// The same water floats a capsule that opts in with Mass = 70, so the standing result above comes from the Mass gate rather than from shallow water.
		buoyant := physics3d.NewCharacterController(physics3d.Vec3{}, 0.3, 1.8)
		buoyant.Mass = 70
		for range 300 {
			res = buoyant.Move(w, physics3d.Vec3{}, step60)
		}
		if !res.InFluid || res.Grounded || !(res.Pos.Y >= 0.15) {
			t.Fatalf("expected a 70 kg character to float in 0.6 m of water, got Pos=%v Grounded=%v InFluid=%v", res.Pos, res.Grounded, res.InFluid)
		}
	})
}

func TestCharacterControllerUpDirectionSphericalPlanet(t *testing.T) {
	w := physics3d.NewWorld()
	w.Gravity = physics3d.Vec3{}

	const planetRadius = float32(10.0)
	w.AddBody(physics3d.NewStaticBody(
		physics3d.SphereShape(physics3d.Sphere{Radius: planetRadius}),
		physics3d.Vec3{},
	))
	gravField := physics3d.NewStaticBody(
		physics3d.SphereShape(physics3d.Sphere{Radius: 30}),
		physics3d.Vec3{},
	)
	gravField.IsTrigger = true
	gravField.Area = physics3d.AreaSettings{
		GravityMode:     physics3d.AreaOverrideReplace,
		PointGravity:    true,
		GravityPoint:    physics3d.Vec3{},
		GravityStrength: 9.81,
	}
	w.AddBody(gravField)

	cc := physics3d.NewCharacterController(physics3d.Vec3{Y: planetRadius}, 0.3, 1.8)
	cc.UpDirection = physics3d.Vec3{Y: 1}
	cc.FloorSnapLength = 0.4

	// Land on North Pole.
	if res := cc.Move(w, physics3d.Vec3{}, step60); !res.Grounded {
		t.Fatalf("failed to ground at North Pole: %+v", res)
	}

	// Walk continuously around the XY great circle (+X at North Pole -> -Y at East Equator -> -X at South Pole -> +Y at West Equator).
	var visitedEast, visitedSouth, visitedWest bool
	for step := range 900 {
		up := cc.Pos.Norm()
		cc.UpDirection = up
		// Tangent vector in XY plane pointing clockwise around +Z: (up.Y, -up.X, 0).
		tangent := physics3d.Vec3{X: up.Y, Y: -up.X, Z: 0}.Norm()
		res := cc.Move(w, tangent.Scale(5.0), step60)
		if !res.Grounded {
			t.Fatalf("step %d: detached while walking around planet at Pos=%v Up=%v", step, res.Pos, up)
		}
		if r := res.Pos.Len(); !approx(r, planetRadius, 0.08) {
			t.Fatalf("step %d: radial distance %v drifted from planetRadius %v (Pos=%v)", step, r, planetRadius, res.Pos)
		}
		if dot := res.GroundNormal.Dot(up); !(dot >= 0.95) {
			t.Fatalf("step %d: GroundNormal %v misaligned with UpDirection %v (dot=%v)", step, res.GroundNormal, up, dot)
		}
		if res.Pos.X > 9.5 {
			visitedEast = true
		}
		if res.Pos.Y < -9.5 {
			visitedSouth = true
		}
		if res.Pos.X < -9.5 {
			visitedWest = true
		}
	}
	if !visitedEast || !visitedSouth || !visitedWest {
		t.Fatalf("character did not circumnavigate sphere: east=%v south=%v west=%v finalPos=%v", visitedEast, visitedSouth, visitedWest, cc.Pos)
	}

	// Jump radially outward from South Pole (UpDirection = -Y) and land cleanly back on the surface.
	cc.Pos = physics3d.Vec3{Y: -planetRadius}
	cc.Vel = physics3d.Vec3{}
	cc.UpDirection = physics3d.Vec3{Y: -1}
	cc.Move(w, physics3d.Vec3{}, step60)
	maxR := cc.Pos.Len()
	for step := range 120 {
		wish := physics3d.Vec3{}
		if step == 0 {
			wish = cc.UpDirection.Scale(5.0)
		}
		res := cc.Move(w, wish, step60)
		if r := res.Pos.Len(); math.IsNaN(float64(r)) || r > maxR {
			maxR = r
		}
	}
	if !(maxR >= planetRadius+0.8) {
		t.Fatalf("expected radial jump off South Pole, maxR=%v", maxR)
	}
	if !cc.Grounded || !approx(cc.Pos.Len(), planetRadius, 0.05) {
		t.Fatalf("expected clean landing back on South Pole: grounded=%v pos=%v", cc.Grounded, cc.Pos)
	}
}

func TestCharacterControllerSlopeCeilingOptionsAndSlideCollisions(t *testing.T) {
	t.Run("IndependentFloorSnapLength", func(t *testing.T) {
		runLedge := func(stepHeight, snapLen float32) (stayedGrounded bool) {
			w := physics3d.NewWorld()
			// Upper platform top at Y = 0.20 for X in [-3, 1]; lower floor top at Y = 0.0 for X in [-3, 6].
			w.AddBody(physics3d.NewStaticBody(
				physics3d.BoxShape(physics3d.BoxFromMinMax(physics3d.Vec3{X: -3, Y: -1, Z: -3}, physics3d.Vec3{X: 6, Y: 0, Z: 3})),
				physics3d.Vec3{},
			))
			w.AddBody(physics3d.NewStaticBody(
				physics3d.BoxShape(physics3d.BoxFromMinMax(physics3d.Vec3{X: -3, Y: 0, Z: -3}, physics3d.Vec3{X: 1.0, Y: 0.20, Z: 3})),
				physics3d.Vec3{},
			))

			cc := physics3d.NewCharacterController(physics3d.Vec3{X: 0.5, Y: 0.20, Z: 0}, 0.3, 1.8)
			cc.StepHeight = stepHeight
			cc.FloorSnapLength = snapLen
			cc.Move(w, physics3d.Vec3{}, step60)

			stayedGrounded = true
			for range 45 {
				res := cc.Move(w, physics3d.Vec3{X: 2.5}, step60)
				if !res.Grounded {
					stayedGrounded = false
				}
			}
			return stayedGrounded
		}

		if runLedge(0.5, 0.05) {
			t.Fatal("FloorSnapLength=0.05 should detach over a 0.20 m drop even with StepHeight=0.5")
		}
		if runLedge(0.5, 0) {
			t.Fatal("FloorSnapLength=0 should disable floor snapping")
		}
		if !runLedge(0, 0.30) {
			t.Fatal("FloorSnapLength=0.30 should snap over a 0.20 m drop even with StepHeight=0")
		}
	})

	t.Run("FloorStopOnSlopeToggle", func(t *testing.T) {
		buildRampWorld := func() (*physics3d.World, physics3d.Vec3) {
			w := physics3d.NewWorld()
			w.AddBody(physics3d.NewStaticBody(
				physics3d.BoxShape(physics3d.BoxFromMinMax(physics3d.Vec3{X: -10, Y: -1, Z: -5}, physics3d.Vec3{X: 15, Y: 0, Z: 5})),
				physics3d.Vec3{},
			))
			const (
				angle30 = float64(30 * math.Pi / 180)
				rampR   = float32(1.0)
				rampLen = float32(10.0)
			)
			cos30 := float32(math.Cos(angle30))
			sin30 := float32(math.Sin(angle30))
			rampA := physics3d.Vec3{X: 0, Y: -rampR / cos30, Z: 0}
			rampB := rampA.Add(physics3d.Vec3{X: rampLen * cos30, Y: rampLen * sin30, Z: 0})
			w.AddBody(physics3d.NewStaticBody(
				physics3d.CapsuleShape(physics3d.Capsule{A: rampA, B: rampB, Radius: rampR}),
				physics3d.Vec3{},
			))
			// Surface height at X = 5.0 is 5 * tan(30°).
			start := physics3d.Vec3{X: 5.0, Y: 5.0 * sin30 / cos30, Z: 0}
			return w, start
		}

		run := func(stopOnSlope bool) (startPos, endPos physics3d.Vec3) {
			w, start := buildRampWorld()
			cc := physics3d.NewCharacterController(start.Add(physics3d.Vec3{Y: 0.02}), 0.3, 1.8)
			cc.FloorStopOnSlope = stopOnSlope
			// Ground onto the ramp.
			for range 5 {
				cc.Move(w, physics3d.Vec3{}, step60)
			}
			startPos = cc.Pos
			for range 60 {
				cc.Move(w, physics3d.Vec3{}, step60)
			}
			return startPos, cc.Pos
		}

		sStop, eStop := run(true)
		if !(sStop.Dist(eStop) <= 0.02) {
			t.Fatalf("FloorStopOnSlope=true drifted on 30-degree ramp: start=%v end=%v", sStop, eStop)
		}
		sSlide, eSlide := run(false)
		if !(eSlide.X < sSlide.X-0.5) || !(eSlide.Y < sSlide.Y-0.25) {
			t.Fatalf("FloorStopOnSlope=false did not slide down 30-degree ramp: start=%v end=%v", sSlide, eSlide)
		}
	})

	t.Run("FloorConstantSpeedToggle", func(t *testing.T) {
		runRampWalk := func(constantSpeed bool, wishX float32) float32 {
			w := physics3d.NewWorld()
			const (
				angle30 = float64(30 * math.Pi / 180)
				rampR   = float32(1.0)
				rampLen = float32(14.0)
			)
			cos30 := float32(math.Cos(angle30))
			sin30 := float32(math.Sin(angle30))
			rampA := physics3d.Vec3{X: 0, Y: -rampR / cos30, Z: 0}
			rampB := rampA.Add(physics3d.Vec3{X: rampLen * cos30, Y: rampLen * sin30, Z: 0})
			w.AddBody(physics3d.NewStaticBody(
				physics3d.CapsuleShape(physics3d.Capsule{A: rampA, B: rampB, Radius: rampR}),
				physics3d.Vec3{},
			))
			startX := float32(6.0)
			cc := physics3d.NewCharacterController(physics3d.Vec3{X: startX, Y: startX*sin30/cos30 + 0.02}, 0.3, 1.8)
			cc.FloorConstantSpeed = constantSpeed
			for range 5 {
				cc.Move(w, physics3d.Vec3{}, step60)
			}
			p0 := cc.Pos
			for range 60 {
				cc.Move(w, physics3d.Vec3{X: wishX}, step60)
			}
			return cc.Pos.Dist(p0)
		}

		upConst := runRampWalk(true, 3.0)
		upVar := runRampWalk(false, 3.0)
		downConst := runRampWalk(true, -3.0)
		downVar := runRampWalk(false, -3.0)

		if !approx(upConst, 3.0, 0.1) || !approx(downConst, 3.0, 0.1) {
			t.Fatalf("FloorConstantSpeed=true surface distances: up=%v down=%v, want ~3.0 each", upConst, downConst)
		}
		if !(upVar < upConst-0.25) {
			t.Fatalf("FloorConstantSpeed=false uphill (%v) should be slower than constant speed (%v)", upVar, upConst)
		}
		if !(downVar > downConst+0.25) {
			t.Fatalf("FloorConstantSpeed=false downhill (%v) should be faster than constant speed (%v)", downVar, downConst)
		}
	})

	t.Run("SlideOnCeilingToggle", func(t *testing.T) {
		runJump := func(slideOnCeiling bool) (posX float32, onCeiling bool) {
			w := physics3d.NewWorld()
			w.AddBody(physics3d.NewStaticBody(
				physics3d.BoxShape(physics3d.BoxFromMinMax(physics3d.Vec3{X: -5, Y: -1, Z: -5}, physics3d.Vec3{X: 5, Y: 0, Z: 5})),
				physics3d.Vec3{},
			))
			// 30-degree sloped ceiling above (0, 2.2, 0): rotated +30 deg around Z so
			// underside normal points (+sin 30°, -cos 30°, 0) = (+0.5, -0.866, 0).
			ceil := physics3d.NewStaticBody(
				physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 4, Y: 0.2, Z: 4}}),
				physics3d.Vec3{X: 0, Y: 2.3, Z: 0},
			)
			ceil.Rot = physics3d.QuatFromAxisAngle(physics3d.Vec3{Z: 1}, float32(30*math.Pi/180))
			w.AddBody(ceil)

			cc := physics3d.NewCharacterController(physics3d.Vec3{Y: 0}, 0.3, 1.8)
			cc.SlideOnCeiling = slideOnCeiling
			cc.Move(w, physics3d.Vec3{}, step60)
			for step := range 20 {
				wish := physics3d.Vec3{}
				if step == 0 {
					wish.Y = 7.0
				}
				res := cc.Move(w, wish, step60)
				onCeiling = onCeiling || res.OnCeiling
			}
			return cc.Pos.X, onCeiling
		}

		xSlide, hitSlide := runJump(true)
		xStop, hitStop := runJump(false)
		if !hitSlide || !hitStop {
			t.Fatalf("expected both jumps to contact sloped ceiling: slide=%v stop=%v", hitSlide, hitStop)
		}
		if !(xSlide >= 0.25) {
			t.Fatalf("SlideOnCeiling=true should slide laterally along sloped ceiling, got Pos.X=%v", xSlide)
		}
		if !(math.Abs(float64(xStop)) <= 0.02) {
			t.Fatalf("SlideOnCeiling=false should stop without lateral slide, got Pos.X=%v", xStop)
		}
	})

	t.Run("SlideCollisionsAndNaNGuards", func(t *testing.T) {
		w := physics3d.NewWorld()
		floor := w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.BoxFromMinMax(physics3d.Vec3{X: -5, Y: -1, Z: -5}, physics3d.Vec3{X: 5, Y: 0, Z: 5})),
			physics3d.Vec3{},
		))
		wall := w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.BoxFromMinMax(physics3d.Vec3{X: 1.0, Y: 0, Z: -3}, physics3d.Vec3{X: 2.0, Y: 3, Z: 3})),
			physics3d.Vec3{},
		))

		cc := physics3d.NewCharacterController(physics3d.Vec3{X: 0.5, Y: 0, Z: 0}, 0.3, 1.8)
		var sawFloor, sawWall bool
		for range 20 {
			res := cc.Move(w, physics3d.Vec3{X: 3.0}, step60)
			for _, col := range res.SlideCollisions {
				if col.Body == floor && col.Normal.Y > 0.9 {
					sawFloor = true
				}
				if col.Body == wall && col.Normal.X < -0.9 {
					sawWall = true
				}
			}
		}
		if !sawFloor || !sawWall {
			t.Fatalf("expected SlideCollisions to report both floor and wall hits: floor=%v wall=%v", sawFloor, sawWall)
		}

		// Non-finite inputs must not corrupt Pos or Vel.
		nan := float32(math.NaN())
		inf := float32(math.Inf(1))
		cc.UpDirection = physics3d.Vec3{X: nan, Y: inf}
		cc.Mass = nan
		cc.FloorSnapLength = inf
		cc.MaxPushForce = nan
		cc.PushForce = inf
		cc.StepHeight = nan
		cc.MaxSlopeAngle = nan
		res := cc.Move(w, physics3d.Vec3{X: nan, Y: inf, Z: -inf}, step60)
		if math.IsNaN(float64(res.Pos.X)) || math.IsNaN(float64(res.Pos.Y)) || math.IsNaN(float64(res.Pos.Z)) ||
			math.IsInf(float64(res.Pos.X), 0) || math.IsInf(float64(res.Pos.Y), 0) || math.IsInf(float64(res.Pos.Z), 0) {
			t.Fatalf("non-finite inputs corrupted Pos: %v", res.Pos)
		}
		if math.IsNaN(float64(cc.Vel.X)) || math.IsNaN(float64(cc.Vel.Y)) || math.IsNaN(float64(cc.Vel.Z)) {
			t.Fatalf("non-finite inputs corrupted Vel: %v", cc.Vel)
		}
	})
}

type singleBlockVoxelGrid struct {
	bx, by, bz int
}

func (g singleBlockVoxelGrid) VoxelSize() float32 { return 1.0 }
func (g singleBlockVoxelGrid) IsSolid(x, y, z int) bool {
	return x == g.bx && y == g.by && z == g.bz
}

func TestCharacterControllerReviewRegressions(t *testing.T) {
	t.Run("UnsupportedLightFallingBoxNoRunaway", func(t *testing.T) {
		for _, stepFirst := range []bool{false, true} {
			w := physics3d.NewWorld()
			boxDef := physics3d.NewDynamicBody(
				physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1.5, Y: 0.25, Z: 1.5}}),
				physics3d.Vec3{Y: 10.0},
				1.0, // very light 1 kg box, unsupported in air
			)
			boxDef.LinearDamping = 0
			boxDef.AngularDamping = 0
			box := w.AddBody(boxDef)

			cc := physics3d.NewCharacterController(physics3d.Vec3{Y: 10.25}, 0.3, 1.8)
			cc.Mass = 70
			for range 60 {
				if stepFirst {
					w.Step(step60)
					cc.Move(w, physics3d.Vec3{}, step60)
				} else {
					cc.Move(w, physics3d.Vec3{}, step60)
					w.Step(step60)
				}
			}
			// Under -9.81 m/s^2 for 1 s, free-fall speed is ~9.81 m/s; coupled floor weight
			// must not pump runaway velocity into the light unsupported box.
			if math.IsNaN(float64(box.Vel.Y)) || math.IsInf(float64(box.Vel.Y), 0) {
				t.Fatalf("stepFirst=%v: non-finite box Vel=%v", stepFirst, box.Vel)
			}
			if !(box.Vel.Y >= -12.0) || !(box.Vel.Y <= -8.0) {
				t.Fatalf("stepFirst=%v: 1 kg free-falling box Vel.Y=%v after 1s, want near -9.81 (no runaway)", stepFirst, box.Vel.Y)
			}
		}
	})

	t.Run("Light2kgSeesawNoExplosion", func(t *testing.T) {
		w := physics3d.NewWorld()
		anchor := w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.2, Y: 0.2, Z: 0.2}}),
			physics3d.Vec3{Y: 3.0},
		))
		plankDef := physics3d.NewDynamicBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 2.5, Y: 0.1, Z: 0.6}}),
			physics3d.Vec3{Y: 3.0},
			2.0, // very light 2 kg seesaw under 70 kg character
		)
		plankDef.AllowSleep = false
		plank := w.AddBody(plankDef)
		w.IgnoreCollision(anchor, plank)
		hinge := physics3d.NewHingeJoint(anchor, plank, physics3d.Vec3{}, physics3d.Vec3{}, physics3d.Vec3{Z: 1})
		w.AddJoint(hinge)

		cc := physics3d.NewCharacterController(physics3d.Vec3{X: 1.8, Y: 3.1, Z: 0}, 0.3, 1.8)
		cc.Mass = 70
		maxAbsOmega := float32(0)
		for range 60 {
			cc.Move(w, physics3d.Vec3{}, step60)
			w.Step(step60)
			if math.IsNaN(float64(plank.AngVel.Z)) || math.IsInf(float64(plank.AngVel.Z), 0) {
				t.Fatalf("non-finite plank AngVel=%v", plank.AngVel)
			}
			if av := float32(math.Abs(float64(plank.AngVel.Z))); math.IsNaN(float64(av)) || av > maxAbsOmega {
				maxAbsOmega = av
			}
		}
		if !(hinge.Angle() < -0.2) {
			t.Fatalf("expected 2 kg seesaw to tilt downward under 70 kg character, angle=%v", hinge.Angle())
		}
		// Maximum gravity-driven tip speed at r=1.8 m over 1 s is bounded (~g/r ~ 5.5 rad/s).
		if !(maxAbsOmega <= 15.0) {
			t.Fatalf("light 2 kg seesaw exploded with max |AngVel.Z|=%v rad/s", maxAbsOmega)
		}
	})

	t.Run("SlideOnCeilingDoesNotBakeCancelledWishIntoAirCarry", func(t *testing.T) {
		run := func(hitTickWishX float32) float32 {
			w := physics3d.NewWorld()
			w.AddBody(physics3d.NewStaticBody(
				physics3d.BoxShape(physics3d.BoxFromMinMax(physics3d.Vec3{X: -10, Y: -1, Z: -5}, physics3d.Vec3{X: 10, Y: 0, Z: 5})),
				physics3d.Vec3{},
			))
			// 30-degree sloped ceiling whose underside normal is (+0.5, -0.866, 0).
			// Place the capsule top right below it so tick 0 hits immediately in Phase 2.
			ceil := physics3d.NewStaticBody(
				physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 6, Y: 0.2, Z: 4}}),
				physics3d.Vec3{X: 0, Y: 2.08, Z: 0},
			)
			ceil.Rot = physics3d.QuatFromAxisAngle(physics3d.Vec3{Z: 1}, float32(30*math.Pi/180))
			w.AddBody(ceil)

			cc := physics3d.NewCharacterController(physics3d.Vec3{Y: 0}, 0.3, 1.8)
			cc.SlideOnCeiling = true
			cc.Move(w, physics3d.Vec3{}, step60)

			// Jump tick with horizontal wish into the sloped ceiling.
			res0 := cc.Move(w, physics3d.Vec3{X: hitTickWishX, Y: 1.5}, step60)
			if !res0.OnCeiling {
				t.Fatalf("wishX=%v: expected ceiling contact on jump tick (Pos=%v)", hitTickWishX, res0.Pos)
			}
			// Release horizontal input on the next tick: Vel.X must reflect only upward-jump
			// deflection, not cancelled wishMove.X.
			cc.Move(w, physics3d.Vec3{}, step60)
			return cc.Vel.X
		}

		vxFromZero := run(0)
		vxFromNeg10 := run(-10)
		vxFromNeg20 := run(-20)
		if !approx(vxFromNeg10, vxFromZero, 0.05) || !approx(vxFromNeg20, vxFromZero, 0.05) {
			t.Fatalf("cancelled horizontal wishMove leaked into airCarryVel: wish=0 -> vx=%v, wish=-10 -> vx=%v, wish=-20 -> vx=%v",
				vxFromZero, vxFromNeg10, vxFromNeg20)
		}
		if !(vxFromNeg20 <= 1.0) {
			t.Fatalf("airborne ceiling drift too large (%v) for jump Y=1.5", vxFromNeg20)
		}

		// Moving away from the sloped ceiling plane (Vel.Dot(normal) > 0) must not be pulled back.
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.BoxFromMinMax(physics3d.Vec3{X: -10, Y: -1, Z: -5}, physics3d.Vec3{X: 10, Y: 0, Z: 5})),
			physics3d.Vec3{},
		))
		ceil := physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 6, Y: 0.2, Z: 4}}),
			physics3d.Vec3{X: 0, Y: 2.08, Z: 0},
		)
		ceil.Rot = physics3d.QuatFromAxisAngle(physics3d.Vec3{Z: 1}, float32(30*math.Pi/180))
		w.AddBody(ceil)
		cc := physics3d.NewCharacterController(physics3d.Vec3{Y: 0}, 0.3, 1.8)
		cc.SlideOnCeiling = true
		cc.Move(w, physics3d.Vec3{}, step60)
		cc.Move(w, physics3d.Vec3{X: 6.0, Y: 1.5}, step60)
		if !(cc.Vel.X >= 5.9) {
			t.Fatalf("expected horizontal velocity moving away from ceiling plane not to be reduced, got Vel=%v", cc.Vel)
		}
	})

	t.Run("OverflowGuardsForResizeAndUpDirection", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.BoxFromMinMax(physics3d.Vec3{X: -5, Y: -1, Z: -5}, physics3d.Vec3{X: 5, Y: 0, Z: 5})),
			physics3d.Vec3{},
		))
		cc := physics3d.NewCharacterController(physics3d.Vec3{Y: 0}, 0.3, 1.8)

		huge := float32(math.MaxFloat32)
		if cc.CanResize(w, huge, 1.8) || cc.TryResize(w, huge, 1.8) {
			t.Fatal("expected MaxFloat32 radius to be rejected due to 2*radius overflow")
		}
		if cc.CanResize(nil, huge*0.75, 1.0) || cc.TryResize(nil, huge*0.75, 1.0) {
			t.Fatal("expected 0.75*MaxFloat32 radius to be rejected even with nil world")
		}
		if cc.Radius != 0.3 || cc.Height != 1.8 {
			t.Fatalf("overflow TryResize mutated dimensions: radius=%v height=%v", cc.Radius, cc.Height)
		}

		// Large finite UpDirection whose LenSq overflows to +Inf must fall back cleanly to (0, 1, 0).
		cc.UpDirection = physics3d.Vec3{X: 1e30, Y: 1e30}
		cap := cc.Capsule()
		if !approx(cap.B.Y-cap.A.Y, 1.2, 1e-4) || cap.A.X != 0 || cap.B.X != 0 {
			t.Fatalf("overflowing UpDirection did not fall back to +Y: cap=%+v", cap)
		}
		res := cc.Move(w, physics3d.Vec3{X: 1.0}, step60)
		if math.IsNaN(float64(res.Pos.X)) || math.IsNaN(float64(res.Pos.Y)) || !res.Grounded {
			t.Fatalf("overflowing UpDirection broke Move: res=%+v", res)
		}
	})

	t.Run("ZeroMassDisablesMaxPushForceOnlyWhileLegacyPushForceWorks", func(t *testing.T) {
		runPush := func(mass, maxPush, pushForce float32) float32 {
			w := physics3d.NewWorld()
			w.AddBody(physics3d.NewStaticBody(
				physics3d.BoxShape(physics3d.BoxFromMinMax(physics3d.Vec3{X: -5, Y: -1, Z: -5}, physics3d.Vec3{X: 10, Y: 0, Z: 5})),
				physics3d.Vec3{},
			))
			crate := w.AddBody(physics3d.NewDynamicBody(
				physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
				physics3d.Vec3{X: 1.5, Y: 0.5},
				5,
			))
			cc := physics3d.NewCharacterController(physics3d.Vec3{}, 0.3, 1.8)
			cc.StepHeight = 0.2
			cc.Mass = mass
			cc.MaxPushForce = maxPush
			cc.PushForce = pushForce
			for range 60 {
				cc.Move(w, physics3d.Vec3{X: 2.0}, step60)
				w.Step(step60)
			}
			return crate.Pos.X - 1.5
		}

		if disp := runPush(0, 200, 0); !(disp <= 0.05) {
			t.Fatalf("Mass=0 with MaxPushForce-only should not push crate, moved %v m", disp)
		}
		if disp := runPush(0, 0, 400); !(disp >= 0.3) {
			t.Fatalf("Mass=0 with legacy PushForce=400 should still push crate, moved %v m", disp)
		}
	})

	t.Run("LeavingFluidResetsFluidState", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.BoxFromMinMax(physics3d.Vec3{X: -10, Y: -1, Z: -5}, physics3d.Vec3{X: 10, Y: 0, Z: 5})),
			physics3d.Vec3{},
		))
		// Water pool spanning X in [-4, 1], Y in [0, 2].
		pool := physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.BoxFromMinMax(physics3d.Vec3{X: -4, Y: 0, Z: -4}, physics3d.Vec3{X: 1, Y: 2, Z: 4})),
			physics3d.Vec3{},
		)
		pool.IsTrigger = true
		pool.Area = physics3d.AreaSettings{
			FluidDensity:    1000,
			FluidLinearDrag: 2.0,
			FluidVelocity:   physics3d.Vec3{X: 1.5, Z: -0.5},
		}
		w.AddBody(pool)

		cc := physics3d.NewCharacterController(physics3d.Vec3{X: 0, Y: 0}, 0.3, 1.8)
		cc.Mass = 800 // stay grounded while wading out
		inRes := cc.Move(w, physics3d.Vec3{}, step60)
		if !inRes.InFluid || !(inRes.SubmergedFraction > 0) || !(inRes.FluidVelocity.X > 0) {
			t.Fatalf("expected InFluid inside pool: inFluid=%v sub=%v fvel=%v", inRes.InFluid, inRes.SubmergedFraction, inRes.FluidVelocity)
		}

		var outRes physics3d.MoveResult
		for range 60 {
			outRes = cc.Move(w, physics3d.Vec3{X: 4.0}, step60)
		}
		if !(cc.Pos.X >= 2.0) {
			t.Fatalf("expected character to walk out of pool, Pos=%v", cc.Pos)
		}
		if outRes.InFluid || outRes.SubmergedFraction != 0 || outRes.FluidVelocity != (physics3d.Vec3{}) {
			t.Fatalf("leaving fluid did not reset MoveResult fluid state: inFluid=%v sub=%v fvel=%v", outRes.InFluid, outRes.SubmergedFraction, outRes.FluidVelocity)
		}
		if cc.InFluid || cc.SubmergedFraction != 0 || cc.FluidVelocity != (physics3d.Vec3{}) {
			t.Fatalf("leaving fluid did not reset CharacterController fluid state: inFluid=%v sub=%v fvel=%v", cc.InFluid, cc.SubmergedFraction, cc.FluidVelocity)
		}
	})

	t.Run("CanResizeNonYUpAndAllColliderTypes", func(t *testing.T) {
		// 1. Non-+Y UpDirection = (+1, 0, 0) blocked by ceiling at X = 1.4, clear once moved in Z.
		wUp := physics3d.NewWorld()
		wUp.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.BoxFromMinMax(physics3d.Vec3{X: 1.4, Y: -2, Z: -2}, physics3d.Vec3{X: 2.0, Y: 2, Z: 2})),
			physics3d.Vec3{},
		))
		ccUp := physics3d.NewCharacterController(physics3d.Vec3{X: 0, Y: 0, Z: 0}, 0.3, 1.0)
		ccUp.UpDirection = physics3d.Vec3{X: 1}
		if ccUp.CanResize(wUp, 0.3, 1.8) || ccUp.TryResize(wUp, 0.3, 1.8) {
			t.Fatal("CanResize/TryResize should block along UpDirection=(1,0,0) against ceiling at X=1.4")
		}
		ccUp.Pos.Z = 4.0
		if !ccUp.TryResize(wUp, 0.3, 1.8) || ccUp.Height != 1.8 {
			t.Fatalf("TryResize along UpDirection=(1,0,0) should succeed when clear: height=%v", ccUp.Height)
		}

		// 2. Dynamic body overhead blocks TryResize.
		wDyn := physics3d.NewWorld()
		dynCeil := wDyn.AddBody(physics3d.NewDynamicBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1, Y: 0.2, Z: 1}}),
			physics3d.Vec3{Y: 1.6}, // bottom at 1.4
			5,
		))
		ccDyn := physics3d.NewCharacterController(physics3d.Vec3{}, 0.3, 1.0)
		if ccDyn.CanResize(wDyn, 0.3, 1.8) {
			t.Fatal("dynamic body overhead should block CanResize")
		}
		dynCeil.Pos.Y = 3.0 // move dynamic body out of the way directly; CanResize must sync broadphase
		if !ccDyn.TryResize(wDyn, 0.3, 1.8) {
			t.Fatal("TryResize should succeed after dynamic overhead body moves clear")
		}

		// 3. TriMeshCollider overhead blocks TryResize.
		wMesh := physics3d.NewWorld()
		wMesh.AddTriMesh(physics3d.NewTriMeshCollider(
			[]physics3d.Vec3{
				{X: -2, Y: 1.4, Z: -2},
				{X: 2, Y: 1.4, Z: -2},
				{X: 2, Y: 1.4, Z: 2},
				{X: -2, Y: 1.4, Z: 2},
			},
			[]uint32{0, 1, 2, 0, 2, 3},
		))
		ccMesh := physics3d.NewCharacterController(physics3d.Vec3{}, 0.3, 1.0)
		if ccMesh.CanResize(wMesh, 0.3, 1.8) {
			t.Fatal("TriMeshCollider overhead should block CanResize")
		}
		ccMesh.Pos.X = 5.0
		if !ccMesh.TryResize(wMesh, 0.3, 1.8) {
			t.Fatal("TryResize should succeed clear of TriMeshCollider")
		}

		// 4. HeightfieldCollider ridge blocks widening/growing into terrain.
		wHF := physics3d.NewWorld()
		wHF.AddHeightfield(physics3d.NewHeightfieldCollider(
			2, 2, 4.0,
			physics3d.Vec3{X: -2, Y: 0, Z: -2},
			[]float32{1.4, 1.4, 1.4, 1.4},
		))
		ccHF := physics3d.NewCharacterController(physics3d.Vec3{Y: 0}, 0.3, 1.0)
		if ccHF.CanResize(wHF, 0.3, 1.8) {
			t.Fatal("HeightfieldCollider intersecting upper capsule should block CanResize")
		}
		ccHF.Pos.X = 10.0
		if !ccHF.TryResize(wHF, 0.3, 1.8) {
			t.Fatal("TryResize should succeed clear of HeightfieldCollider")
		}

		// 5. VoxelCollider solid block overhead blocks TryResize.
		wVox := physics3d.NewWorld()
		wVox.AddVoxelCollider(physics3d.NewVoxelCollider(singleBlockVoxelGrid{bx: 0, by: 1, bz: 0}))
		ccVox := physics3d.NewCharacterController(physics3d.Vec3{X: 0.5, Y: 0, Z: 0.5}, 0.3, 0.9)
		if ccVox.CanResize(wVox, 0.3, 1.8) {
			t.Fatal("VoxelCollider overhead block should block CanResize")
		}
		ccVox.Pos.X = 3.5
		if !ccVox.TryResize(wVox, 0.3, 1.8) {
			t.Fatal("TryResize should succeed clear of VoxelCollider block")
		}
	})

	t.Run("WakesSleepingDynamicBodiesViaWallPushAndGroundWeight", func(t *testing.T) {
		// 1. Wall push via MaxPushForce wakes a sleeping dynamic crate.
		w1 := physics3d.NewWorld()
		w1.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.BoxFromMinMax(physics3d.Vec3{X: -10, Y: -1, Z: -10}, physics3d.Vec3{X: 10, Y: 0, Z: 10})),
			physics3d.Vec3{},
		))
		crate := w1.AddBody(physics3d.NewDynamicBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
			physics3d.Vec3{X: 1.5, Y: 0.5},
			5,
		))
		for range 120 {
			w1.Step(step60)
		}
		if !crate.Sleeping {
			t.Fatal("expected crate to fall asleep before character push")
		}
		cc1 := physics3d.NewCharacterController(physics3d.Vec3{X: 0.65, Y: 0}, 0.3, 1.8)
		cc1.StepHeight = 0.2
		cc1.Mass = 70
		cc1.MaxPushForce = 200
		for range 10 {
			cc1.Move(w1, physics3d.Vec3{X: 2.0}, step60)
			w1.Step(step60)
		}
		if crate.Sleeping || !(crate.Pos.X > 1.52) {
			t.Fatalf("expected wall push to wake and move sleeping crate: sleeping=%v pos=%v", crate.Sleeping, crate.Pos)
		}

		// 2. Ground weight via Mass wakes a sleeping dynamic body underfoot.
		w2 := physics3d.NewWorld()
		w2.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.BoxFromMinMax(physics3d.Vec3{X: -10, Y: -1, Z: -10}, physics3d.Vec3{X: 10, Y: 0, Z: 10})),
			physics3d.Vec3{},
		))
		slab := w2.AddBody(physics3d.NewDynamicBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1.5, Y: 0.25, Z: 1.5}}),
			physics3d.Vec3{Y: 0.25},
			10,
		))
		for range 120 {
			w2.Step(step60)
		}
		if !slab.Sleeping {
			t.Fatal("expected dynamic slab to fall asleep before character stands on it")
		}
		cc2 := physics3d.NewCharacterController(physics3d.Vec3{Y: 0.5}, 0.3, 1.8)
		cc2.Mass = 70
		res := cc2.Move(w2, physics3d.Vec3{}, step60)
		if !res.Grounded || res.GroundBody != slab {
			t.Fatalf("expected character to stand on slab: grounded=%v body=%v", res.Grounded, res.GroundBody)
		}
		if slab.Sleeping {
			t.Fatal("expected character ground weight to wake sleeping dynamic GroundBody")
		}
	})

	t.Run("ZeroHeightMovesAsSphere", func(t *testing.T) {
		// Height is clamped to 2*Radius, so a controller literal that leaves Height at 0 moves as a sphere instead of freezing in place.
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.BoxFromMinMax(physics3d.Vec3{X: -10, Y: -1, Z: -10}, physics3d.Vec3{X: 10, Y: 0, Z: 10})),
			physics3d.Vec3{},
		))
		cc := &physics3d.CharacterController{Pos: physics3d.Vec3{Y: 5}, Radius: 0.5, StepHeight: 0.35}
		res := cc.Move(w, physics3d.Vec3{X: 1}, step60)
		if !(res.Pos.X > 0) || !(res.Pos.Y < 5) {
			t.Fatalf("expected a zero-Height controller to move and fall, got Pos=%v", res.Pos)
		}
		for range 240 {
			res = cc.Move(w, physics3d.Vec3{}, step60)
		}
		if !res.Grounded || !approx(res.Pos.Y, 0, 0.02) {
			t.Fatalf("expected a zero-Height controller to land on the floor, got Pos=%v Grounded=%v", res.Pos, res.Grounded)
		}
	})

	t.Run("DynamicGroundBodySleepsUnderStandingCharacter", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.BoxFromMinMax(physics3d.Vec3{X: -10, Y: -1, Z: -10}, physics3d.Vec3{X: 10, Y: 0, Z: 10})),
			physics3d.Vec3{},
		))
		slab := w.AddBody(physics3d.NewDynamicBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1.5, Y: 0.25, Z: 1.5}}),
			physics3d.Vec3{Y: 0.25},
			10,
		))
		cc := physics3d.NewCharacterController(physics3d.Vec3{Y: 0.5}, 0.3, 1.8)
		cc.Mass = 70
		slept := false
		for range 300 {
			cc.Move(w, physics3d.Vec3{}, step60)
			w.Step(step60)
			if slab.Sleeping {
				slept = true
				break
			}
		}
		if !slept {
			t.Fatalf("expected the slab to fall asleep under a standing character: vel=%v angVel=%v", slab.Vel, slab.AngVel)
		}
		for i := range 60 {
			res := cc.Move(w, physics3d.Vec3{}, step60)
			w.Step(step60)
			if !res.Grounded || res.GroundBody != slab || !slab.Sleeping {
				t.Fatalf("frame %d: expected the slab to stay asleep under an unchanged load: grounded=%v sleeping=%v", i, res.Grounded, slab.Sleeping)
			}
		}
		// Walking moves the load point, which wakes the slab again.
		cc.Move(w, physics3d.Vec3{X: 2}, step60)
		if slab.Sleeping {
			t.Fatal("expected walking across the slab to wake it")
		}
	})

	t.Run("SleepingGroundBodyWakesWhenLoadGoesAway", func(t *testing.T) {
		// A raft that fell asleep under a standing character must wake when the load leaves, or it stays frozen at its loaded depth.
		setup := func(t *testing.T) (*physics3d.World, *physics3d.Body, *physics3d.CharacterController) {
			t.Helper()
			w := physics3d.NewWorld()
			water := physics3d.NewStaticBody(
				physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 20, Y: 2.5, Z: 20}}),
				physics3d.Vec3{Y: -2.5},
			)
			water.IsTrigger = true
			water.Area = physics3d.AreaSettings{FluidDensity: 1000, FluidLinearDrag: 6.0, FluidAngularDrag: 4.0}
			w.AddBody(water)
			raftDef := physics3d.NewDynamicBody(
				physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1.0, Y: 0.25, Z: 1.0}}),
				physics3d.Vec3{Y: 0.15},
				400,
			)
			raftDef.LockRotation = true
			raftDef.LinearDamping = 0
			raft := w.AddBody(raftDef)
			cc := physics3d.NewCharacterController(physics3d.Vec3{Y: raft.Pos.Y + 0.25}, 0.3, 1.8)
			cc.Mass = 200
			for range 600 {
				cc.Move(w, physics3d.Vec3{}, step60)
				w.Step(step60)
				if raft.Sleeping {
					break
				}
			}
			if !raft.Sleeping || cc.GroundBody != raft {
				t.Fatalf("expected the loaded raft to fall asleep under the character: sleeping=%v groundBody=%v Y=%v", raft.Sleeping, cc.GroundBody, raft.Pos.Y)
			}
			return w, raft, cc
		}

		t.Run("JumpOff", func(t *testing.T) {
			w, raft, cc := setup(t)
			loadedY := raft.Pos.Y
			cc.Vel.Y = 8
			res := cc.Move(w, physics3d.Vec3{}, step60)
			if res.Grounded {
				t.Fatalf("expected the jump to leave the raft, got Pos=%v", res.Pos)
			}
			if raft.Sleeping {
				t.Fatal("expected the raft to wake when the character jumps off")
			}
			w.Step(step60)
			for range 29 {
				cc.Move(w, physics3d.Vec3{}, step60)
				w.Step(step60)
			}
			if cc.Grounded {
				t.Fatalf("expected the character to still be airborne, got Pos=%v", cc.Pos)
			}
			if rise := raft.Pos.Y - loadedY; !(rise >= 0.02) {
				t.Fatalf("expected the unloaded raft to rise, rose %v m (loadedY=%v Y=%v sleeping=%v)", rise, loadedY, raft.Pos.Y, raft.Sleeping)
			}
		})

		t.Run("MassSetToZero", func(t *testing.T) {
			w, raft, cc := setup(t)
			cc.Mass = 0
			res := cc.Move(w, physics3d.Vec3{}, step60)
			if !res.Grounded || res.GroundBody != raft {
				t.Fatalf("expected the character to stay on the raft: grounded=%v", res.Grounded)
			}
			if raft.Sleeping {
				t.Fatal("expected the raft to wake when the character's Mass drops to 0")
			}
		})
	})
}
