package scene3d_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

func TestOrbitControllerAzimuthAutoRotateAndGroundPan(t *testing.T) {
	// Azimuth clamps active when MinYaw < MaxYaw, unbounded when both are 0.
	unbounded := scene3d.NewOrbitController(math3d.Vec3Zero(), 10)
	unbounded.Orbit(math3d.DegToRad(500), 0)
	if !math3d.ApproxEqual(unbounded.Yaw, math3d.DegToRad(500), 1e-4) {
		t.Fatalf("unbounded yaw = %v deg, want 500", math3d.RadToDeg(unbounded.Yaw))
	}

	clamped := scene3d.NewOrbitController(math3d.Vec3Zero(), 10)
	clamped.MinYaw = -math3d.DegToRad(45)
	clamped.MaxYaw = math3d.DegToRad(60)
	clamped.Orbit(math3d.DegToRad(120), 0)
	if !math3d.ApproxEqual(clamped.Yaw, math3d.DegToRad(60), 1e-4) {
		t.Fatalf("clamped max yaw = %v deg, want 60", math3d.RadToDeg(clamped.Yaw))
	}
	clamped.Orbit(-math3d.DegToRad(300), 0)
	if !math3d.ApproxEqual(clamped.Yaw, -math3d.DegToRad(45), 1e-4) {
		t.Fatalf("clamped min yaw = %v deg, want -45", math3d.RadToDeg(clamped.Yaw))
	}

	// AutoRotate advances yaw in Step/Update (with custom and default speeds) and respects yaw clamps.
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(60), 16.0/9.0, 0.1, 200)
	auto := scene3d.NewOrbitController(math3d.Vec3Zero(), 8)
	auto.AutoRotate = true
	auto.AutoRotateSpeed = math3d.DegToRad(90) // 90 deg/s
	auto.Update(cam, 500*time.Millisecond)
	if !math3d.ApproxEqual(auto.Yaw, math3d.DegToRad(45), 1e-4) {
		t.Fatalf("AutoRotate yaw after 0.5s = %v deg, want 45", math3d.RadToDeg(auto.Yaw))
	}
	// Default AutoRotateSpeed (30 deg/s when 0) + damping.
	autoDef := scene3d.NewOrbitController(math3d.Vec3Zero(), 8)
	autoDef.AutoRotate = true
	autoDef.Damping = 12
	for range 60 {
		autoDef.Update(cam, time.Second/60)
	}
	if !(autoDef.Yaw > math3d.DegToRad(20)) || !(autoDef.Yaw < math3d.DegToRad(31)) {
		t.Fatalf("damped default AutoRotate yaw after 1s = %v deg, want in (20, 31)", math3d.RadToDeg(autoDef.Yaw))
	}

	// MapController preset: PanGroundPlane keeps Target.Y strictly invariant at arbitrary pitch & yaw.
	mc := scene3d.NewMapController(math3d.Vec3{X: 1, Y: 2.5, Z: -3}, 12)
	if mc.PanMode != scene3d.PanGroundPlane {
		t.Fatalf("NewMapController PanMode = %v, want PanGroundPlane", mc.PanMode)
	}
	mc.SetAngles(0, math3d.DegToRad(60))
	mc.Pan(3, 4) // yaw=0: right=+X, forward=-Z on XZ ground
	want := math3d.Vec3{X: 4, Y: 2.5, Z: -7}
	if !mc.Target.ApproxEqual(want, 1e-4) {
		t.Fatalf("ground pan at yaw=0: Target = %v, want %v", mc.Target, want)
	}
	// Steep top-down pitch (89 deg) at yaw=90 deg: right=-Z, forward=-X, Y stays 2.5.
	mc.SetAngles(math3d.DegToRad(90), math3d.DegToRad(89))
	mc.Pan(2, 5)
	want2 := math3d.Vec3{X: -1, Y: 2.5, Z: -9}
	if !mc.Target.ApproxEqual(want2, 1e-4) {
		t.Fatalf("ground pan at yaw=90,pitch=89: Target = %v, want %v", mc.Target, want2)
	}
	// MapController pitch stays >= 0 (above ground).
	mc.Orbit(0, -math3d.DegToRad(120))
	if !(mc.Pitch >= -1e-6) {
		t.Fatalf("MapController pitch dropped below ground: %v", mc.Pitch)
	}
}

func TestOrbitControllerOrthoZoomAndZoomToCursor(t *testing.T) {
	// Orthographic OrthoHeight scales proportionally with Distance.
	orthoCam := scene3d.NewOrthographicCamera(math3d.Vec3Zero(), 20, 16.0/9.0, 0.1, 200)
	orbit := scene3d.NewOrbitController(math3d.Vec3Zero(), 10)
	orbit.Apply(orthoCam)
	if !math3d.ApproxEqual(orthoCam.Projection.OrthoHeight, 20, 1e-4) {
		t.Fatalf("initial OrthoHeight = %v, want 20", orthoCam.Projection.OrthoHeight)
	}
	orbit.ZoomBy(2.0) // Distance 10 -> 5
	orbit.Apply(orthoCam)
	if !math3d.ApproxEqual(orthoCam.Projection.OrthoHeight, 10, 1e-4) {
		t.Fatalf("zoomed-in OrthoHeight = %v, want 10", orthoCam.Projection.OrthoHeight)
	}
	orbit.ZoomBy(0.5) // Distance 5 -> 10
	orbit.Apply(orthoCam)
	if !math3d.ApproxEqual(orthoCam.Projection.OrthoHeight, 20, 1e-4) {
		t.Fatalf("zoomed-out OrthoHeight = %v, want 20", orthoCam.Projection.OrthoHeight)
	}

	// ZoomToCursor invariance across Perspective and Orthographic, GroundPlane and ScreenSpace.
	const viewW, viewH = float32(800), float32(600)
	const cursorX, cursorY = float32(620), float32(190)

	cases := []struct {
		name    string
		ortho   bool
		panMode scene3d.OrbitPanMode
		factor  float32
	}{
		{"perspective_screen_in", false, scene3d.PanScreenSpace, 1.8},
		{"perspective_screen_out", false, scene3d.PanScreenSpace, 0.6},
		{"perspective_ground_in", false, scene3d.PanGroundPlane, 2.0},
		{"ortho_screen_in", true, scene3d.PanScreenSpace, 1.75},
		{"ortho_ground_in", true, scene3d.PanGroundPlane, 2.25},
		{"ortho_ground_out", true, scene3d.PanGroundPlane, 0.5},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var cam *scene3d.Camera
			if tc.ortho {
				cam = scene3d.NewOrthographicCamera(math3d.Vec3Zero(), 16, viewW/viewH, 0.1, 200)
			} else {
				cam = scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(55), viewW/viewH, 0.1, 200)
			}
			ctrl := scene3d.NewOrbitController(math3d.Vec3{X: 1, Y: 0, Z: -2}, 15)
			ctrl.PanMode = tc.panMode
			ctrl.SetAngles(math3d.DegToRad(30), math3d.DegToRad(40))
			ctrl.Apply(cam)

			// Find world point under cursor on target plane BEFORE zoom.
			ray := cam.ScreenRay(cursorX, cursorY, viewW, viewH)
			planeNormal := cam.Forward().Neg()
			if tc.panMode == scene3d.PanGroundPlane {
				planeNormal = math3d.Vec3Up()
			}
			tHit, ok := ray.IntersectPlane(math3d.PlaneFromPointNormal(ctrl.Target, planeNormal))
			if !ok {
				t.Fatal("before-zoom cursor ray missed target plane")
			}
			anchor := ray.At(tHit)

			ctrl.ZoomToCursor(cam, cursorX, cursorY, viewW, viewH, tc.factor)
			ctrl.Apply(cam)

			gotScreen, _, vis := cam.WorldToScreen(anchor, viewW, viewH)
			if !vis {
				t.Fatalf("anchor %v not visible after ZoomToCursor", anchor)
			}
			if !(math.Abs(float64(gotScreen.X-cursorX)) <= 1e-2) || !(math.Abs(float64(gotScreen.Y-cursorY)) <= 1e-2) {
				t.Fatalf("anchor projected to (%v, %v), want (%v, %v)", gotScreen.X, gotScreen.Y, cursorX, cursorY)
			}
			if tc.panMode == scene3d.PanGroundPlane && !math3d.ApproxEqual(ctrl.Target.Y, 0, 1e-4) {
				t.Fatalf("ground-plane ZoomToCursor altered Target.Y to %v", ctrl.Target.Y)
			}
		})
	}
}

func TestOrbitControllerNaNAndInfGuards(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(60), 1, 0.1, 100)
	orbit := scene3d.NewOrbitController(math3d.Vec3{X: 1, Y: 2, Z: 3}, 10)
	orbit.Apply(cam)

	orbit.Orbit(nan, 0.1)
	orbit.Orbit(0.1, inf)
	orbit.Zoom(nan)
	orbit.ZoomBy(nan)
	orbit.ZoomBy(0)
	orbit.ZoomBy(-2)
	orbit.SetDistance(inf)
	orbit.SetTarget(math3d.Vec3{X: nan})
	orbit.SetAngles(nan, 0)
	orbit.Pan(nan, inf)
	orbit.ZoomToCursor(cam, nan, 100, 800, 600, 1.5)
	orbit.ZoomToCursor(cam, 100, 100, 0, 600, 1.5)
	orbit.ZoomToCursor(cam, 100, 100, 800, 600, -1)

	if !orbit.Target.ApproxEqual(math3d.Vec3{X: 1, Y: 2, Z: 3}, 1e-5) || orbit.Yaw != 0 || orbit.Pitch != 0 || orbit.Distance != 10 {
		t.Fatalf("non-finite inputs corrupted OrbitController: %+v", orbit)
	}

	var nilOrbit *scene3d.OrbitController
	nilOrbit.Orbit(1, 1)
	nilOrbit.Zoom(1)
	nilOrbit.ZoomBy(2)
	nilOrbit.Pan(1, 1)
	nilOrbit.ZoomToCursor(cam, 10, 10, 100, 100, 2)
	nilOrbit.Update(cam, time.Second)
}

func TestArcballControllerGimbalFreeTumblingAndOrtho(t *testing.T) {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(60), 1, 0.1, 200)
	ab := scene3d.NewArcballController(math3d.Vec3{X: 1, Y: 2, Z: 3}, 10)
	ab.Apply(cam)

	// Continuously tumble pitch past 90° and 180° (completely upside-down) to 360° with zero gimbal lock.
	const steps = 36
	stepAngle := float32(2*math.Pi) / steps
	sawUpsideDown := false
	for i := range steps {
		ab.Rotate(0, stepAngle)
		ab.Apply(cam)

		// Camera always stays at exact distance from target and faces target.
		if !math3d.ApproxEqual(cam.Pos.Dist(ab.Target), 10, 1e-3) {
			t.Fatalf("step %d: distance = %v, want 10", i, cam.Pos.Dist(ab.Target))
		}
		wantFwd := ab.Target.Sub(cam.Pos).Norm()
		if !cam.Forward().ApproxEqual(wantFwd, 1e-3) {
			t.Fatalf("step %d: cam.Forward() = %v, want %v", i, cam.Forward(), wantFwd)
		}
		if cam.Up().Y < -0.9 {
			sawUpsideDown = true
		}
	}
	if !sawUpsideDown {
		t.Fatal("ArcballController never inverted past ±90° pole")
	}
	// After full 360° loop, returns to original forward and up.
	if !cam.Forward().ApproxEqual(math3d.Vec3Forward(), 1e-3) || !cam.Up().ApproxEqual(math3d.Vec3Up(), 1e-3) {
		t.Fatalf("after 360° tumble: forward=%v up=%v, want (0,0,-1) and (0,1,0)", cam.Forward(), cam.Up())
	}

	// Virtual-sphere DragArcball inside sphere and outside sphere (hyperbolic sheet).
	ab2 := scene3d.NewArcballController(math3d.Vec3Zero(), 10)
	ab2.DragArcball(400, 300, 500, 300, 800, 600)
	ab2.Apply(cam)
	// Dragging pointer right orbits camera left (-X), making scene appear to spin right.
	if !(cam.Pos.X < -0.1) {
		t.Fatalf("DragArcball right drag placed camera at X=%v, expected < -0.1", cam.Pos.X)
	}
	// Hyperbolic-sheet outer drag (outside sphere radius) remains finite and normalized.
	ab2.DragArcball(790, 10, 790, 590, 800, 600)
	ab2.Apply(cam)
	if !cam.Pos.IsFinite() || !math3d.ApproxEqual(ab2.Rot.Len(), 1, 1e-4) {
		t.Fatalf("outer DragArcball produced invalid pose: pos=%v rot=%v", cam.Pos, ab2.Rot)
	}

	// Damping + Orthographic zoom + Pan.
	orthoCam := scene3d.NewOrthographicCamera(math3d.Vec3Zero(), 12, 1, 0.1, 100)
	ab3 := scene3d.NewArcballController(math3d.Vec3Zero(), 6)
	ab3.Damping = 10
	ab3.Apply(orthoCam)
	ab3.Rotate(math3d.DegToRad(90), 0)
	ab3.ZoomBy(2.0) // desired distance 6 -> 3, OrthoHeight 12 -> 6
	ab3.Pan(2, -1)

	ab3.Update(orthoCam, 16*time.Millisecond)
	if !(ab3.Distance > 3) || !(ab3.Distance < 6) {
		t.Fatalf("expected partial damped distance after 16ms, got %v", ab3.Distance)
	}
	for range 120 {
		ab3.Update(orthoCam, 16*time.Millisecond)
	}
	if !math3d.ApproxEqual(ab3.Distance, 3, 1e-3) || !math3d.ApproxEqual(orthoCam.Projection.OrthoHeight, 6, 1e-2) {
		t.Fatalf("converged distance=%v orthoHeight=%v, want 3 and 6", ab3.Distance, orthoCam.Projection.OrthoHeight)
	}

	// NaN/Inf safety.
	nan := float32(math.NaN())
	ab3.DragArcball(nan, 0, 10, 10, 100, 100)
	ab3.Rotate(nan, 0)
	ab3.Roll(nan)
	ab3.Zoom(nan)
	ab3.Pan(nan, 0)
	if !ab3.Target.IsFinite() || !math3d.ApproxEqual(ab3.Rot.Len(), 1, 1e-4) {
		t.Fatalf("NaN corrupted ArcballController: %+v", ab3)
	}
}

func TestFlyController6DOFRollAndDamping(t *testing.T) {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(70), 16.0/9.0, 0.1, 300)
	fly := scene3d.NewFreeFlyController(math3d.Vec3Zero())
	fly.MoveSpeed = 10
	fly.BoostMultiplier = 2.5

	// 90° roll around local +Z rotates local +X to +Y and local +Y to -X.
	fly.Roll(math.Pi / 2)
	if !fly.Right().ApproxEqual(math3d.Vec3{Y: 1}, 1e-4) || !fly.Up().ApproxEqual(math3d.Vec3{X: -1}, 1e-4) {
		t.Fatalf("after +90° roll: right=%v up=%v, want (0,1,0) and (-1,0,0)", fly.Right(), fly.Up())
	}

	// Unclamped vertical pitch loop past ±90° (180° pitch flips forward from -Z to +Z).
	fly2 := scene3d.NewFreeFlyController(math3d.Vec3Zero())
	fly2.Look(0, math.Pi)
	if !fly2.Forward().ApproxEqual(math3d.Vec3{Z: 1}, 1e-4) || !fly2.Up().ApproxEqual(math3d.Vec3{Y: -1}, 1e-4) {
		t.Fatalf("after 180° pitch: forward=%v up=%v, want (0,0,1) and (0,-1,0)", fly2.Forward(), fly2.Up())
	}

	// MoveKeys diagonal normalization + Shift boost.
	fly3 := scene3d.NewFreeFlyController(math3d.Vec3Zero())
	fly3.MoveSpeed = 4
	fly3.BoostMultiplier = 3
	fly3.MoveKeys(scene3d.FlyMoveInput{Forward: true, Right: true, Boost: true}, time.Second)
	// Expected total distance = 4 * 3 = 12 along normalized (+X, 0, -Z).
	if !math3d.ApproxEqual(fly3.Pos.Len(), 12, 1e-4) {
		t.Fatalf("diagonal boosted distance = %v, want 12 (pos=%v)", fly3.Pos.Len(), fly3.Pos)
	}
	if !math3d.ApproxEqual(fly3.Pos.X, -fly3.Pos.Z, 1e-4) {
		t.Fatalf("diagonal direction not 45°: %v", fly3.Pos)
	}

	// MoveDamping + LookDamping convergence.
	fly4 := scene3d.NewFreeFlyController(math3d.Vec3Zero())
	fly4.MoveSpeed = 10
	fly4.MoveDamping = 10
	fly4.LookDamping = 10
	fly4.Look(math.Pi/2, 0)
	fly4.Move(1, 0, 0, false, time.Second) // moves 10 units along desired forward (-X)

	fly4.Update(cam, 16*time.Millisecond)
	if !(fly4.Pos.Len() > 0) || !(fly4.Pos.Len() < 10) {
		t.Fatalf("expected partial damped fly Pos after 16ms, got %v", fly4.Pos)
	}
	for range 120 {
		fly4.Update(cam, 16*time.Millisecond)
	}
	if !cam.Pos.ApproxEqual(math3d.Vec3{X: -10}, 1e-2) {
		t.Fatalf("damped FlyController converged pos = %v, want (-10, 0, 0)", cam.Pos)
	}
	if !cam.Forward().ApproxEqual(math3d.Vec3{X: -1}, 1e-2) {
		t.Fatalf("damped FlyController converged forward = %v, want (-1, 0, 0)", cam.Forward())
	}

	// MaxLookDelta and NaN/Inf guards.
	fly4.MaxLookDelta = 0.5
	rotBefore := fly4.Rot
	fly4.Look(2.0, 0)
	fly4.Roll(2.0)
	fly4.Look(float32(math.NaN()), 0)
	if !fly4.Rot.ApproxEqual(rotBefore, 1e-5) {
		t.Fatalf("spike or NaN changed FlyController Rot from %v to %v", rotBefore, fly4.Rot)
	}
}

func TestCameraInputAdapterPointerWheelAndTouch(t *testing.T) {
	const viewW, viewH = float32(800), float32(600)

	// 1. OrbitController with pointer orbit, Shift+primary pan, wheel ZoomToCursor, and 1/2-finger touch.
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(60), viewW/viewH, 0.1, 200)
	orbit := scene3d.NewOrbitController(math3d.Vec3Zero(), 10)
	orbit.Apply(cam)
	adapter := scene3d.NewOrbitInputAdapter(orbit, cam)
	adapter.Config.ZoomToCursor = true

	// Primary drag orbits.
	if g := adapter.PointerDown(scene3d.PointerInput{X: 400, Y: 300, ViewW: viewW, ViewH: viewH, Button: scene3d.PointerButtonPrimary}); g != scene3d.CameraGestureOrbit {
		t.Fatalf("primary PointerDown gesture = %v, want CameraGestureOrbit", g)
	}
	adapter.PointerMove(scene3d.PointerInput{X: 450, Y: 280, ViewW: viewW, ViewH: viewH, Button: scene3d.PointerButtonPrimary})
	adapter.PointerUp(scene3d.PointerInput{Button: scene3d.PointerButtonPrimary})
	if orbit.Yaw == 0 || orbit.Pitch == 0 {
		t.Fatalf("pointer orbit did not change angles: yaw=%v pitch=%v", orbit.Yaw, orbit.Pitch)
	}
	if adapter.ActiveGesture() != scene3d.CameraGestureNone {
		t.Fatalf("gesture still active after PointerUp: %v", adapter.ActiveGesture())
	}

	// Shift+Primary drag pans.
	targetBefore := orbit.Target
	if g := adapter.PointerDown(scene3d.PointerInput{
		X: 400, Y: 300, ViewW: viewW, ViewH: viewH,
		Button:    scene3d.PointerButtonPrimary,
		Modifiers: scene3d.InputModifiers{Shift: true},
	}); g != scene3d.CameraGesturePan {
		t.Fatalf("Shift+Primary gesture = %v, want CameraGesturePan", g)
	}
	adapter.PointerMove(scene3d.PointerInput{X: 500, Y: 300, ViewW: viewW, ViewH: viewH})
	adapter.PointerUp(scene3d.PointerInput{Button: scene3d.PointerButtonPrimary})
	if orbit.Target == targetBefore {
		t.Fatal("Shift+Primary pan did not move Target")
	}

	// Wheel scroll zooms in (negative DeltaY) and out (positive DeltaY).
	distBefore := orbit.Distance
	if !adapter.Wheel(scene3d.WheelInput{X: 600, Y: 200, ViewW: viewW, ViewH: viewH, DeltaY: -120}) {
		t.Fatal("Wheel returned false")
	}
	if !(orbit.Distance < distBefore) {
		t.Fatalf("negative DeltaY did not zoom in: before=%v after=%v", distBefore, orbit.Distance)
	}

	// Touch 1-finger orbit.
	yawBefore := orbit.Yaw
	adapter.TouchStart(scene3d.TouchInput{Points: []scene3d.TouchPoint{{ID: 1, X: 200, Y: 200}}, ViewW: viewW, ViewH: viewH})
	adapter.TouchMove(scene3d.TouchInput{Points: []scene3d.TouchPoint{{ID: 1, X: 260, Y: 220}}, ViewW: viewW, ViewH: viewH})
	if orbit.Yaw == yawBefore {
		t.Fatal("1-finger touch drag did not orbit")
	}

	// Touch 2-finger pinch (spread apart zooms in) + midpoint pan simultaneously.
	distBefore = orbit.Distance
	targetBefore = orbit.Target
	adapter.TouchStart(scene3d.TouchInput{
		Points: []scene3d.TouchPoint{{ID: 1, X: 350, Y: 300}, {ID: 2, X: 450, Y: 300}},
		ViewW:  viewW, ViewH: viewH,
	})
	// Spread from 100px to 200px (2x zoom in) and shift midpoint right by +40px.
	adapter.TouchMove(scene3d.TouchInput{
		Points: []scene3d.TouchPoint{{ID: 1, X: 340, Y: 300}, {ID: 2, X: 540, Y: 300}},
		ViewW:  viewW, ViewH: viewH,
	})
	if !(orbit.Distance < distBefore*0.7) {
		t.Fatalf("2-finger pinch spread did not zoom in: before=%v after=%v", distBefore, orbit.Distance)
	}
	if orbit.Target == targetBefore {
		t.Fatal("2-finger touch midpoint translation did not pan Target")
	}
	// Transition from 2 fingers to 1 finger re-anchors cleanly with zero jump.
	yawAfterPinch := orbit.Yaw
	adapter.TouchEnd(scene3d.TouchInput{Points: []scene3d.TouchPoint{{ID: 1, X: 340, Y: 300}}, ViewW: viewW, ViewH: viewH})
	adapter.TouchMove(scene3d.TouchInput{Points: []scene3d.TouchPoint{{ID: 1, X: 340, Y: 300}}, ViewW: viewW, ViewH: viewH})
	if orbit.Yaw != yawAfterPinch {
		t.Fatalf("2->1 finger lift caused yaw jump: %v -> %v", yawAfterPinch, orbit.Yaw)
	}

	// 2. MapController adapter uses MapCameraBinding (primary=Pan, secondary=Orbit).
	mapCtrl := scene3d.NewMapController(math3d.Vec3Zero(), 15)
	mapAdapter := scene3d.NewOrbitInputAdapter(mapCtrl, cam)
	if g := mapAdapter.PointerDown(scene3d.PointerInput{X: 100, Y: 100, ViewW: viewW, ViewH: viewH, Button: scene3d.PointerButtonPrimary}); g != scene3d.CameraGesturePan {
		t.Fatalf("MapController primary drag gesture = %v, want Pan", g)
	}
	mapAdapter.PointerUp(scene3d.PointerInput{})
	if g := mapAdapter.PointerDown(scene3d.PointerInput{X: 100, Y: 100, ViewW: viewW, ViewH: viewH, Button: scene3d.PointerButtonSecondary}); g != scene3d.CameraGestureOrbit {
		t.Fatalf("MapController secondary drag gesture = %v, want Orbit", g)
	}

	// 3. Arcball & Fly adapters.
	ab := scene3d.NewArcballController(math3d.Vec3Zero(), 10)
	abAdapter := scene3d.NewArcballInputAdapter(ab, cam)
	abAdapter.PointerDown(scene3d.PointerInput{X: 400, Y: 300, ViewW: viewW, ViewH: viewH, Button: scene3d.PointerButtonPrimary})
	abAdapter.PointerMove(scene3d.PointerInput{X: 480, Y: 250, ViewW: viewW, ViewH: viewH})
	abAdapter.PointerUp(scene3d.PointerInput{})
	if ab.Rot.ApproxEqual(math3d.QuatIdentity(), 1e-3) {
		t.Fatal("ArcballInputAdapter primary drag did not rotate ArcballController")
	}

	fly := scene3d.NewFreeFlyController(math3d.Vec3Zero())
	flyAdapter := scene3d.NewFlyInputAdapter(fly, cam)
	flyAdapter.PointerDown(scene3d.PointerInput{X: 400, Y: 300, ViewW: viewW, ViewH: viewH, Button: scene3d.PointerButtonPrimary, Modifiers: scene3d.InputModifiers{Alt: true}})
	flyAdapter.PointerMove(scene3d.PointerInput{X: 500, Y: 300, ViewW: viewW, ViewH: viewH})
	flyAdapter.PointerUp(scene3d.PointerInput{})
	if fly.Rot.ApproxEqual(math3d.QuatIdentity(), 1e-3) {
		t.Fatal("FlyInputAdapter Alt+Primary drag did not roll FlyController")
	}
}

func TestCameraInputAdapterFlyZoomUninitializedPanAndTouchIDs(t *testing.T) {
	const viewW, viewH = float32(800), float32(600)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(60), viewW/viewH, 0.1, 200)

	// 1. FlyController wheel zoom scales linearly with MoveSpeed (not MoveSpeed^2).
	flySlow := scene3d.NewFreeFlyController(math3d.Vec3Zero())
	flySlow.MoveSpeed = 5
	aSlow := scene3d.NewFlyInputAdapter(flySlow, cam)
	aSlow.Wheel(scene3d.WheelInput{DeltaY: -100})

	flyFast := scene3d.NewFreeFlyController(math3d.Vec3Zero())
	flyFast.MoveSpeed = 10
	aFast := scene3d.NewFlyInputAdapter(flyFast, cam)
	aFast.Wheel(scene3d.WheelInput{DeltaY: -100})

	distSlow := flySlow.Pos.Len()
	distFast := flyFast.Pos.Len()
	if !(distSlow > 0) || !math3d.ApproxEqual(distFast, 2*distSlow, 1e-4) {
		t.Fatalf("FlyController wheel zoom not linear in MoveSpeed: speed=5 -> %v, speed=10 -> %v (want 2x)", distSlow, distFast)
	}

	// 2. Uninitialized struct-literal FlyController pan does not teleport to origin and uses desiredRot.
	rawFly := &scene3d.FlyController{
		Pos:         math3d.Vec3{X: 10, Y: 5, Z: -3},
		MoveSpeed:   4,
		LookDamping: 10,
	}
	rawFly.Look(math.Pi/2, 0) // desiredRot turned +90° around Y while Rot still at identity
	aRaw := scene3d.NewFlyInputAdapter(rawFly, cam)
	aRaw.PointerDown(scene3d.PointerInput{X: 400, Y: 300, ViewW: viewW, ViewH: viewH, Button: scene3d.PointerButtonMiddle})
	aRaw.PointerMove(scene3d.PointerInput{X: 450, Y: 300, ViewW: viewW, ViewH: viewH, Button: scene3d.PointerButtonMiddle})
	aRaw.PointerUp(scene3d.PointerInput{Button: scene3d.PointerButtonMiddle})
	// Must remain near (10, 5, -3) (no teleport to origin) and move along desiredRot's right axis (-Z -> +Z when dragging right).
	if !(rawFly.Pos.Dist(math3d.Vec3{X: 10, Y: 5, Z: -3}) <= 2.0) {
		t.Fatalf("uninitialized FlyController pan teleported to %v", rawFly.Pos)
	}
	if !math3d.ApproxEqual(rawFly.Pos.X, 10, 1e-4) || !(rawFly.Pos.Z > -3) {
		t.Fatalf("FlyController pan did not use desiredRot (+90° yaw -> right=-Z): pos=%v", rawFly.Pos)
	}

	// 3. Multi-touch ID tracking: duplicate IDs, 1-finger ID swap, 3->2 finger lift, and unordered 2-finger IDs.
	orbit := scene3d.NewOrbitController(math3d.Vec3Zero(), 10)
	oa := scene3d.NewOrbitInputAdapter(orbit, cam)

	// Duplicate IDs are deduplicated to 1 touch (must not trigger 2-finger pinch).
	oa.TouchStart(scene3d.TouchInput{
		Points: []scene3d.TouchPoint{{ID: 7, X: 100, Y: 100}, {ID: 7, X: 300, Y: 100}},
		ViewW:  viewW, ViewH: viewH,
	})
	dist0 := orbit.Distance
	oa.TouchMove(scene3d.TouchInput{
		Points: []scene3d.TouchPoint{{ID: 7, X: 100, Y: 100}, {ID: 7, X: 500, Y: 100}},
		ViewW:  viewW, ViewH: viewH,
	})
	if orbit.Distance != dist0 {
		t.Fatalf("duplicate TouchPoint.ID triggered pinch zoom: %v -> %v", dist0, orbit.Distance)
	}

	// 1-finger ID swap re-anchors with ZERO orbit jump.
	yaw0 := orbit.Yaw
	if oa.TouchMove(scene3d.TouchInput{
		Points: []scene3d.TouchPoint{{ID: 99, X: 700, Y: 500}},
		ViewW:  viewW, ViewH: viewH,
	}) {
		t.Fatal("1-finger ID swap unexpectedly applied orbit delta instead of re-anchoring")
	}
	if orbit.Yaw != yaw0 {
		t.Fatalf("1-finger ID swap caused yaw jump: %v -> %v", yaw0, orbit.Yaw)
	}

	// 3->2 finger lift where tracked contact ID 1 lifts leaving [2, 3]: re-anchors without pan/zoom jump.
	oa.TouchStart(scene3d.TouchInput{
		Points: []scene3d.TouchPoint{{ID: 1, X: 100, Y: 300}, {ID: 2, X: 200, Y: 300}, {ID: 3, X: 700, Y: 300}},
		ViewW:  viewW, ViewH: viewH,
	})
	distBefore := orbit.Distance
	targetBefore := orbit.Target
	if oa.TouchMove(scene3d.TouchInput{
		Points: []scene3d.TouchPoint{{ID: 2, X: 200, Y: 300}, {ID: 3, X: 700, Y: 300}},
		ViewW:  viewW, ViewH: viewH,
	}) {
		t.Fatal("3->2 contact ID change unexpectedly emitted pan/zoom jump")
	}
	if orbit.Distance != distBefore || orbit.Target != targetBefore {
		t.Fatalf("3->2 contact ID change shifted state: dist=%v->%v target=%v->%v", distBefore, orbit.Distance, targetBefore, orbit.Target)
	}

	// Unordered 2-finger pair ([3, 2] matching [2, 3]) continues pinching smoothly.
	if !oa.TouchMove(scene3d.TouchInput{
		Points: []scene3d.TouchPoint{{ID: 3, X: 750, Y: 300}, {ID: 2, X: 150, Y: 300}},
		ViewW:  viewW, ViewH: viewH,
	}) {
		t.Fatal("unordered 2-finger pair [3, 2] failed to continue pinch")
	}
	if !(orbit.Distance < distBefore) {
		t.Fatalf("unordered 2-finger spread did not zoom in: %v -> %v", distBefore, orbit.Distance)
	}
}

func TestOrbitGroundPlaneAboveHorizonOrthoFloorAndArcballFloat64Norm(t *testing.T) {
	const viewW, viewH = float32(800), float32(600)

	// 1. PanGroundPlane ZoomToCursor aimed above the horizon keeps Target.Y strictly on ground plane.
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(60), viewW/viewH, 0.1, 200)
	mc := scene3d.NewMapController(math3d.Vec3{X: 2, Y: 0, Z: -3}, 12)
	mc.SetAngles(0, math3d.DegToRad(5)) // low elevation: top of screen (y=5) looks above horizon
	mc.Apply(cam)

	targetBefore := mc.Target
	mc.ZoomToCursor(cam, viewW*0.5, 5, viewW, viewH, 1.5)
	if mc.Target != targetBefore {
		t.Fatalf("above-horizon PanGroundPlane ZoomToCursor shifted Target from %v to %v", targetBefore, mc.Target)
	}
	if !math3d.ApproxEqual(mc.Distance, 8, 1e-4) {
		t.Fatalf("above-horizon PanGroundPlane ZoomToCursor distance = %v, want 8", mc.Distance)
	}

	// 2. Orthographic ZoomToCursor hitting the 1e-4 OrthoHeight floor does not drift Target.
	orthoCam := scene3d.NewOrthographicCamera(math3d.Vec3Zero(), 1e-4, viewW/viewH, 0.1, 200)
	oc := scene3d.NewOrbitController(math3d.Vec3{X: 1, Y: 2, Z: 3}, 10)
	oc.Apply(orthoCam)
	tBefore := oc.Target
	oc.ZoomToCursor(orthoCam, 650, 120, viewW, viewH, 2.0) // OrthoHeight stays clamped at 1e-4
	if oc.Target != tBefore {
		t.Fatalf("OrthoHeight-floored ZoomToCursor drifted Target from %v to %v", tBefore, oc.Target)
	}

	// 3. NaN Damping behaves consistently as undamped across mutators.
	oc.Damping = float32(math.NaN())
	oc.Orbit(0.25, 0)
	if !math3d.ApproxEqual(oc.Yaw, 0.25, 1e-5) {
		t.Fatalf("NaN Damping did not update Yaw immediately: %v", oc.Yaw)
	}

	// 4. ArcballController.ProjectToSphere handles huge coordinates without float32 overflow.
	ab := scene3d.NewArcballController(math3d.Vec3Zero(), 10)
	v := ab.ProjectToSphere(1e20, 1e20)
	if !v.IsFinite() || !math3d.ApproxEqual(v.Len(), 1, 1e-4) {
		t.Fatalf("ProjectToSphere(1e20, 1e20) = %v (len=%v), want finite unit vector", v, v.Len())
	}
}
