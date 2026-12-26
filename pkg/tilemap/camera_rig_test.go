package tilemap_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestCameraRigDeadZoneSilenceAndEdges(t *testing.T) {
	// Centered 25% x 25% dead zone on a 320x180 view at zoom 1 -> [-40, +40] x [-22.5, +22.5].
	cam := &tilemap.Camera{X: 100, Y: 100, Zoom: 1, Width: 320, Height: 180}
	rig := &tilemap.CameraRig{
		Camera:   cam,
		DeadZone: core.Bounds{Size: core.Size{Width: 0.25, Height: 0.25}},
	}
	dt := time.Second / 60

	// Small movements strictly inside the dead zone must not move the camera at all.
	for _, pt := range []core.Point{
		{X: 100, Y: 100},
		{X: 139.5, Y: 100},
		{X: 60.5, Y: 100},
		{X: 100, Y: 122},
		{X: 100, Y: 78},
		{X: 130, Y: 115},
	} {
		rig.Step(pt, core.Point{}, 0, dt)
		if cam.X != 100 || cam.Y != 100 {
			t.Fatalf("inside dead zone at %+v: camera moved to (%g, %g), want (100, 100)", pt, cam.X, cam.Y)
		}
	}

	// Crossing each of the four edges drags the camera by the overshoot past that edge.
	rig.Step(core.Point{X: 150, Y: 100}, core.Point{}, 0, dt) // +10 past right edge (140)
	if !(math.Abs(float64(cam.X-110)) <= 1e-4) || cam.Y != 100 {
		t.Fatalf("after right edge overshoot: pos = (%g, %g), want (110, 100)", cam.X, cam.Y)
	}
	rig.Step(core.Point{X: 60, Y: 100}, core.Point{}, 0, dt) // -10 past left edge (110-40=70)
	if !(math.Abs(float64(cam.X-100)) <= 1e-4) || cam.Y != 100 {
		t.Fatalf("after left edge overshoot: pos = (%g, %g), want (100, 100)", cam.X, cam.Y)
	}
	rig.Step(core.Point{X: 100, Y: 130}, core.Point{}, 0, dt) // +7.5 past bottom edge (122.5)
	if cam.X != 100 || !(math.Abs(float64(cam.Y-107.5)) <= 1e-4) {
		t.Fatalf("after bottom edge overshoot: pos = (%g, %g), want (100, 107.5)", cam.X, cam.Y)
	}
	rig.Step(core.Point{X: 100, Y: 80}, core.Point{}, 0, dt) // -5 past top edge (107.5-22.5=85)
	if cam.X != 100 || !(math.Abs(float64(cam.Y-102.5)) <= 1e-4) {
		t.Fatalf("after top edge overshoot: pos = (%g, %g), want (100, 102.5)", cam.X, cam.Y)
	}

	// Asymmetric drag margins via DragMargins: left=0.1 (-32), right=0.2 (+64), top=0.05 (-9), bottom=0.15 (+27).
	asymCam := &tilemap.Camera{X: 200, Y: 200, Zoom: 1, Width: 320, Height: 180}
	asymRig := &tilemap.CameraRig{
		Camera:   asymCam,
		DeadZone: tilemap.DragMargins(0.1, 0.2, 0.05, 0.15),
	}
	asymRig.Step(core.Point{X: 263, Y: 226}, core.Point{}, 0, dt)
	if asymCam.X != 200 || asymCam.Y != 200 {
		t.Fatalf("inside asymmetric dead zone: moved to (%g, %g), want (200, 200)", asymCam.X, asymCam.Y)
	}
	asymRig.Step(core.Point{X: 160, Y: 185}, core.Point{}, 0, dt) // left overshoot -8 (168->160), top overshoot -6 (191->185)
	if !(math.Abs(float64(asymCam.X-192)) <= 1e-3) || !(math.Abs(float64(asymCam.Y-194)) <= 1e-3) {
		t.Fatalf("asymmetric overshoot: pos = (%g, %g), want (192, 194)", asymCam.X, asymCam.Y)
	}
}

func TestCameraRigOffsetAndLookAheadClamping(t *testing.T) {
	cam := &tilemap.Camera{X: 0, Y: 0, Zoom: 1, Width: 320, Height: 180}
	rig := &tilemap.CameraRig{
		Camera:        cam,
		Offset:        core.Point{X: 10, Y: -20},
		LookAhead:     core.Point{X: 0.5, Y: 0.5},
		MaxLookAhead:  50,
		PositionSpeed: 10,
	}
	dt := time.Second / 60

	// Moving fast diagonally: raw look-ahead would be (150, 200) -> length 250, capped to 50 -> (30, 40).
	target := core.Point{X: 100, Y: 100}
	vel := core.Point{X: 300, Y: 400}
	for range 240 {
		rig.Step(target, vel, 0, dt)
	}
	wantX := float32(100 + 10 + 30)
	wantY := float32(100 - 20 + 40)
	if !(math.Abs(float64(cam.X-wantX)) <= 1e-2) || !(math.Abs(float64(cam.Y-wantY)) <= 1e-2) {
		t.Fatalf("after moving with capped look-ahead: pos = (%g, %g), want (%g, %g)", cam.X, cam.Y, wantX, wantY)
	}

	// Stopping smoothly returns look-ahead back to target + Offset.
	for range 240 {
		rig.Step(target, core.Point{}, 0, dt)
	}
	if !(math.Abs(float64(cam.X-110)) <= 1e-2) || !(math.Abs(float64(cam.Y-80)) <= 1e-2) {
		t.Fatalf("after stopping: pos = (%g, %g), want (110, 80)", cam.X, cam.Y)
	}
}

func TestCameraRigRotationWrapAndFollowFlag(t *testing.T) {
	dt := time.Second / 60

	// FollowRotation: false leaves camera rotation untouched.
	camIgnore := &tilemap.Camera{Rotation: 0.4}
	rigIgnore := &tilemap.CameraRig{Camera: camIgnore, RotationSpeed: 8, FollowRotation: false}
	for range 60 {
		rigIgnore.Step(core.Point{}, core.Point{}, 2.0, dt)
	}
	if camIgnore.Rotation != 0.4 {
		t.Fatalf("FollowRotation=false changed rotation to %g, want 0.4", camIgnore.Rotation)
	}

	// FollowRotation: true turns across the +π / -π seam along the shortest arc (total arc 0.2 rad, not ~6.08 rad).
	camWrap := &tilemap.Camera{Rotation: math.Pi - 0.1}
	rigWrap := &tilemap.CameraRig{Camera: camWrap, RotationSpeed: 8, FollowRotation: true}
	targetRot := float32(-math.Pi + 0.1)
	for i := range 180 {
		rigWrap.Step(core.Point{}, core.Point{}, targetRot, dt)
		// Every intermediate angle must stay within 0.11 rad of ±π (never swinging through 0).
		distFromPi := math.Abs(math.Remainder(float64(camWrap.Rotation)-math.Pi, 2*math.Pi))
		if !(distFromPi <= 0.11) {
			t.Fatalf("step %d: rotation %g swung away from ±π (dist=%g)", i, camWrap.Rotation, distFromPi)
		}
	}
	if diff := math.Abs(math.Remainder(float64(camWrap.Rotation-targetRot), 2*math.Pi)); !(diff <= 1e-3) {
		t.Fatalf("after wrap convergence: rotation = %g, want %g (diff=%g)", camWrap.Rotation, targetRot, diff)
	}
}

func TestCameraRigZoomAndFrameRateIndependence(t *testing.T) {
	run := func(steps int, total time.Duration) (float32, float32, float32, float32) {
		cam := &tilemap.Camera{X: 0, Y: 0, Zoom: 1, Rotation: 0, Width: 320, Height: 180}
		rig := &tilemap.CameraRig{
			Camera:         cam,
			PositionSpeed:  6,
			RotationSpeed:  5,
			ZoomSpeed:      4,
			FollowRotation: true,
		}
		rig.SetZoom(2.5)
		dt := total / time.Duration(steps)
		for range steps {
			rig.Step(core.Point{X: 200, Y: -100}, core.Point{}, 1.2, dt)
		}
		return cam.X, cam.Y, cam.Rotation, cam.Zoom
	}

	x60, y60, r60, z60 := run(60, 500*time.Millisecond)
	x120, y120, r120, z120 := run(120, 500*time.Millisecond)
	if !(math.Abs(float64(x60-x120)) <= 1e-3) ||
		!(math.Abs(float64(y60-y120)) <= 1e-3) ||
		!(math.Abs(float64(r60-r120)) <= 1e-4) ||
		!(math.Abs(float64(z60-z120)) <= 1e-4) {
		t.Fatalf("frame-rate mismatch: 60Hz=(%g,%g,%g,%g) vs 120Hz=(%g,%g,%g,%g)",
			x60, y60, r60, z60, x120, y120, r120, z120)
	}

	// Converges to target zoom after enough time, and ignores invalid SetZoom values.
	cam := &tilemap.Camera{Zoom: 1}
	rig := &tilemap.CameraRig{Camera: cam, ZoomSpeed: 8}
	rig.SetZoom(2.0)
	rig.SetZoom(0)
	rig.SetZoom(-3)
	rig.SetZoom(float32(math.NaN()))
	rig.SetZoom(float32(math.Inf(1)))
	for range 180 {
		rig.Step(core.Point{}, core.Point{}, 0, time.Second/60)
	}
	if !(math.Abs(float64(cam.Zoom-2.0)) <= 1e-3) {
		t.Fatalf("zoom after convergence = %g, want 2.0", cam.Zoom)
	}
}

func TestCameraRigSmoothedLimitsOnBoundsChange(t *testing.T) {
	roomA := core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 640, Height: 360}}
	roomB := core.Bounds{Origin: core.Point{X: 640, Y: 0}, Size: core.Size{Width: 640, Height: 360}}

	cam := &tilemap.Camera{X: 480, Y: 180, Zoom: 1, Width: 320, Height: 180, Bounds: &roomA}
	rig := &tilemap.CameraRig{
		Camera:        cam,
		PositionSpeed: 0, // snap position so only LimitSpeed paces the bounds transition
		LimitSpeed:    6,
	}
	dt := time.Second / 60

	// First step initializes in Room A at x=480 (clamped right edge of Room A).
	rig.Step(core.Point{X: 620, Y: 180}, core.Point{}, 0, dt)
	if cam.X != 480 {
		t.Fatalf("initial room A pos = %g, want 480", cam.X)
	}

	// Switch Bounds to Room B (target clamped X is 800 = 640 + 160).
	cam.Bounds = &roomB
	rig.Step(core.Point{X: 660, Y: 180}, core.Point{}, 0, dt)
	if !(cam.X > 480) || !(cam.X < 750) {
		t.Fatalf("first step after bounds change jumped to %g, want smooth intermediate between 480 and 750", cam.X)
	}

	prevX := cam.X
	for range 240 {
		rig.Step(core.Point{X: 660, Y: 180}, core.Point{}, 0, dt)
		if !(cam.X >= prevX-1e-4) {
			t.Fatalf("camera moved backward during smoothed limit transition: %g -> %g", prevX, cam.X)
		}
		prevX = cam.X
	}
	if !(math.Abs(float64(cam.X-800)) <= 1e-2) {
		t.Fatalf("after limit convergence: cam.X = %g, want 800", cam.X)
	}

	// Snap immediately cuts to new Bounds without easing.
	cam.Bounds = &roomA
	rig.Snap(core.Point{X: 50, Y: 180}, 0)
	if cam.X != 160 || cam.Y != 180 {
		t.Fatalf("after Snap in room A: pos = (%g, %g), want (160, 180)", cam.X, cam.Y)
	}
}

func TestCameraTraumaShakeAccumulationSmoothnessAndDeterminism(t *testing.T) {
	type sample struct {
		trauma float32
		off    core.Point
		roll   float32
	}
	run := func(seed uint64) []sample {
		cam := &tilemap.Camera{
			X:            100,
			Y:            50,
			Zoom:         1.5,
			Width:        320,
			Height:       180,
			ShakeSeed:    seed,
			ShakeProfile: tilemap.ShakeProfile{MaxOffset: 20, MaxRoll: 0.1, Frequency: 10, Decay: 2.0},
		}
		cam.AddTrauma(0.4)
		cam.AddTrauma(0.4) // additive -> 0.8
		if !(math.Abs(float64(cam.Trauma()-0.8)) <= 1e-5) {
			t.Fatalf("additive trauma = %g, want 0.8", cam.Trauma())
		}
		cam.AddTrauma(0.5) // clamped to 1.0
		if cam.Trauma() != 1 {
			t.Fatalf("clamped trauma = %g, want 1", cam.Trauma())
		}

		// WorldToView / ViewToWorld round-trip and VisibleBounds hold during rotational trauma shake.
		p := core.Point{X: 145, Y: 72}
		if back := cam.ViewToWorld(cam.WorldToView(p)); !nearPt(back, p, 1e-2) {
			t.Fatalf("trauma shake round-trip failed: %+v -> %+v", p, back)
		}
		vb := cam.VisibleBounds()
		for _, vc := range []core.Point{{X: 0, Y: 0}, {X: 320, Y: 0}, {X: 0, Y: 180}, {X: 320, Y: 180}} {
			wc := cam.ViewToWorld(vc)
			if !(float64(wc.X) >= float64(vb.Origin.X)-1e-2) ||
				!(float64(wc.Y) >= float64(vb.Origin.Y)-1e-2) ||
				!(float64(wc.X) <= float64(vb.Origin.X+vb.Size.Width)+1e-2) ||
				!(float64(wc.Y) <= float64(vb.Origin.Y+vb.Size.Height)+1e-2) {
				t.Fatalf("view corner %+v -> %+v escaped VisibleBounds %+v", vc, wc, vb)
			}
		}

		dt := time.Second / 100 // 10ms steps; at decay 2.0/s, trauma decays from 1 to 0 in 500ms (50 steps).
		out := []sample{{cam.Trauma(), cam.ShakeOffset(), cam.ShakeRoll()}}
		for range 60 {
			cam.Update(dt)
			out = append(out, sample{cam.Trauma(), cam.ShakeOffset(), cam.ShakeRoll()})
		}
		return out
	}

	a := run(12345)
	b := run(12345)
	c := run(99999)

	// Deterministic for identical seed.
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("step %d: non-deterministic trauma sample %+v != %+v", i, a[i], b[i])
		}
	}
	if a[0].off == c[0].off && a[0].roll == c[0].roll {
		t.Fatalf("different seeds produced identical trauma sample %+v", a[0])
	}

	// Non-zero, bounded by profile*trauma^2, and smooth across adjacent frames.
	sawNonZeroOff := false
	sawNonZeroRoll := false
	for i := 0; i < 45; i++ {
		s := a[i]
		sq := float64(s.trauma) * float64(s.trauma)
		if !(math.Abs(float64(s.off.X)) <= 20*sq+1e-3) || !(math.Abs(float64(s.off.Y)) <= 20*sq+1e-3) {
			t.Fatalf("step %d: offset %+v exceeded quadratic bound %g", i, s.off, 20*sq)
		}
		if !(math.Abs(float64(s.roll)) <= 0.1*sq+1e-4) {
			t.Fatalf("step %d: roll %g exceeded quadratic bound %g", i, s.roll, 0.1*sq)
		}
		if s.off.X != 0 || s.off.Y != 0 {
			sawNonZeroOff = true
		}
		if s.roll != 0 {
			sawNonZeroRoll = true
		}
		if i > 0 {
			// At freq=10 Hz and dt=0.01 s, dx=0.1, so smooth noise changes smoothly between frames.
			dx := math.Abs(float64(s.off.X - a[i-1].off.X))
			dy := math.Abs(float64(s.off.Y - a[i-1].off.Y))
			if !(dx <= 10) || !(dy <= 10) {
				t.Fatalf("step %d: excessive jump (%g, %g) between adjacent smooth-noise frames", i, dx, dy)
			}
		}
	}
	if !sawNonZeroOff || !sawNonZeroRoll {
		t.Fatalf("expected non-zero trauma offset (%v) and roll (%v)", sawNonZeroOff, sawNonZeroRoll)
	}

	// Exact zero once decayed (>= 500ms).
	for i := 51; i < len(a); i++ {
		if a[i].trauma != 0 || a[i].off != (core.Point{}) || a[i].roll != 0 {
			t.Fatalf("step %d: after decay got %+v, want exact zero", i, a[i])
		}
	}
}

func TestCameraTraumaApplyAndParallax(t *testing.T) {
	cam := &tilemap.Camera{
		X:         80,
		Y:         40,
		Zoom:      2,
		Rotation:  0.2,
		Width:     320,
		Height:    180,
		ShakeSeed: 77,
	}
	cam.AddTrauma(1)
	off := cam.ShakeOffset()
	roll := cam.ShakeRoll()
	if off == (core.Point{}) || roll == 0 {
		t.Fatalf("expected non-zero default trauma offset %+v and roll %g", off, roll)
	}

	p := cam.Parallax(0.5, 0.25)
	if !(math.Abs(float64(p.Rotation-(cam.Rotation+roll))) <= 1e-5) {
		t.Fatalf("Parallax rotation = %g, want %g", p.Rotation, cam.Rotation+roll)
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{Children: []core.Node{
			core.Canvas{TestID: "got", Style: core.Style{Width: core.Pt(320), Height: core.Pt(180)}, Draw: func(d *core.Drawing, _ core.Size) {
				cam.Apply(d)
			}},
			core.Canvas{TestID: "want", Style: core.Style{Width: core.Pt(320), Height: core.Pt(180)}, Draw: func(d *core.Drawing, _ core.Size) {
				d.Translate(160, 90)
				d.Scale(2, 2)
				d.Rotate(-(0.2 + roll))
				d.Translate(-(80 + float32(off.X)), -(40 + float32(off.Y)))
			}},
		}}
	})
	sameOps(t, app.Find("got").Drawing, app.Find("want").Drawing)

	// SetTrauma(0) cancels immediately to exact zero.
	cam.SetTrauma(0)
	if cam.Trauma() != 0 || cam.ShakeOffset() != (core.Point{}) || cam.ShakeRoll() != 0 {
		t.Fatalf("SetTrauma(0) left trauma=%g off=%+v roll=%g", cam.Trauma(), cam.ShakeOffset(), cam.ShakeRoll())
	}
}

func TestCameraRigGuardsNonFiniteAndZeroOrHugeDT(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))

	// Nil safety.
	var nilRig *tilemap.CameraRig
	nilRig.SetZoom(2)
	nilRig.Snap(core.Point{X: 1, Y: 2}, 0)
	nilRig.Step(core.Point{X: 1, Y: 2}, core.Point{}, 0, time.Second/60)

	var nilCam *tilemap.Camera
	nilCam.AddTrauma(0.5)
	nilCam.SetTrauma(0.5)
	nilCam.Update(time.Second / 60)
	if nilCam.Trauma() != 0 || nilCam.ShakeRoll() != 0 || nilCam.ShakeOffset() != (core.Point{}) {
		t.Fatal("nil Camera shake getters returned non-zero")
	}

	cam := &tilemap.Camera{X: 50, Y: 60, Zoom: 1.5, Rotation: 0.25, Width: 320, Height: 180}
	rig := &tilemap.CameraRig{
		Camera:         cam,
		PositionSpeed:  8,
		RotationSpeed:  8,
		ZoomSpeed:      8,
		LimitSpeed:     8,
		FollowRotation: true,
	}
	// dt <= 0 is a no-op.
	rig.Step(core.Point{X: 500, Y: 500}, core.Point{X: 100, Y: 100}, 1.0, 0)
	rig.Step(core.Point{X: 500, Y: 500}, core.Point{X: 100, Y: 100}, 1.0, -time.Second)
	if cam.X != 50 || cam.Y != 60 || cam.Rotation != 0.25 || cam.Zoom != 1.5 {
		t.Fatalf("dt <= 0 mutated camera to (%g,%g,z=%g,r=%g)", cam.X, cam.Y, cam.Zoom, cam.Rotation)
	}

	// NaN/Inf inputs never corrupt camera state.
	rig.Step(core.Point{X: core.Points(nan), Y: core.Points(inf)}, core.Point{X: core.Points(nan), Y: 0}, nan, time.Second/60)
	cam.AddTrauma(nan)
	cam.AddTrauma(inf)
	cam.AddTrauma(-1)
	if math.IsNaN(float64(cam.X)) || math.IsNaN(float64(cam.Y)) || math.IsNaN(float64(cam.Rotation)) || math.IsNaN(float64(cam.Zoom)) || cam.Trauma() != 0 {
		t.Fatalf("non-finite inputs corrupted camera: %+v trauma=%g", *cam, cam.Trauma())
	}

	// Huge dt converges cleanly without NaN or Inf.
	rig.SetZoom(2)
	rig.Step(core.Point{X: 300, Y: -100}, core.Point{}, 0.5, 1000*time.Hour)
	if !(math.Abs(float64(cam.X-300)) <= 1e-3) || !(math.Abs(float64(cam.Y+100)) <= 1e-3) || !(math.Abs(float64(cam.Zoom-2)) <= 1e-3) || !(math.Abs(float64(cam.Rotation-0.5)) <= 1e-3) {
		t.Fatalf("huge dt did not converge cleanly: (%g,%g,z=%g,r=%g)", cam.X, cam.Y, cam.Zoom, cam.Rotation)
	}
}

func TestCameraRigAndTraumaZeroAllocs(t *testing.T) {
	bounds := core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 1000, Height: 600}}
	cam := &tilemap.Camera{X: 200, Y: 200, Zoom: 1, Width: 320, Height: 180, Bounds: &bounds, ShakeSeed: 42}
	rig := &tilemap.CameraRig{
		Camera:         cam,
		Offset:         core.Point{X: 0, Y: -16},
		DeadZone:       tilemap.DragMargins(0.1, 0.15, 0.1, 0.15),
		LookAhead:      core.Point{X: 0.2, Y: 0.1},
		MaxLookAhead:   48,
		PositionSpeed:  8,
		RotationSpeed:  6,
		ZoomSpeed:      4,
		LimitSpeed:     6,
		FollowRotation: true,
	}
	rig.SetZoom(1.25)
	dt := time.Second / 60

	allocs := testing.AllocsPerRun(100, func() {
		rig.Step(core.Point{X: 350, Y: 220}, core.Point{X: 120, Y: -20}, 0.1, dt)
		cam.AddTrauma(0.1)
		cam.Update(dt)
	})
	if allocs != 0 {
		t.Fatalf("CameraRig.Step + AddTrauma + Update allocated %g times per run, want 0", allocs)
	}
}

func TestCameraRigRotatedDeadZoneAndDragMarginsClamping(t *testing.T) {
	// Camera rotated clockwise by pi/2: view +X maps to world +Y, view +Y maps to world -X.
	// View 320x180 with 25% x 25% dead zone -> view local [-40, +40] x [-22.5, +22.5]
	// -> world delta Y in [-40, +40], world delta X in [-22.5, +22.5].
	cam := &tilemap.Camera{X: 100, Y: 100, Zoom: 1, Rotation: math.Pi / 2, Width: 320, Height: 180}
	rig := &tilemap.CameraRig{
		Camera:   cam,
		DeadZone: core.Bounds{Size: core.Size{Width: 0.25, Height: 0.25}},
	}
	dt := time.Second / 60

	// Inside rotated dead zone: |dx| <= 22.5 and |dy| <= 40 must not move camera.
	for _, pt := range []core.Point{
		{X: 120, Y: 138},
		{X: 80, Y: 62},
	} {
		rig.Step(pt, core.Point{}, 0, dt)
		if cam.X != 100 || cam.Y != 100 {
			t.Fatalf("inside rotated dead zone at %+v: camera moved to (%g, %g), want (100, 100)", pt, cam.X, cam.Y)
		}
	}

	// Moving +50 in world Y overshoots the rotated view-X edge (+40) by +10 in world Y.
	rig.Step(core.Point{X: 100, Y: 150}, core.Point{}, 0, dt)
	if !(math.Abs(float64(cam.X-100)) <= 1e-3) || !(math.Abs(float64(cam.Y-110)) <= 1e-3) {
		t.Fatalf("rotated world-Y overshoot: pos = (%g, %g), want (100, 110)", cam.X, cam.Y)
	}
	// Moving +32.5 in world X overshoots the rotated view-Y edge (+22.5) by +10 in world X.
	rig.Step(core.Point{X: 132.5, Y: 110}, core.Point{}, 0, dt)
	if !(math.Abs(float64(cam.X-110)) <= 1e-3) || !(math.Abs(float64(cam.Y-110)) <= 1e-3) {
		t.Fatalf("rotated world-X overshoot: pos = (%g, %g), want (110, 110)", cam.X, cam.Y)
	}

	// DragMargins clamps negative/NaN/Inf to 0 and scales opposite sums > 1 proportionally to 1.
	nan := float32(math.NaN())
	dz := tilemap.DragMargins(0.8, 0.8, -0.5, nan)
	if !(math.Abs(float64(dz.Size.Width-1)) <= 1e-5) || !(math.Abs(float64(dz.Origin.X)) <= 1e-5) ||
		dz.Size.Height != 0 || dz.Origin.Y != 0 {
		t.Fatalf("DragMargins(0.8, 0.8, -0.5, NaN) = %+v, want width=1 originX=0 height=0 originY=0", dz)
	}
	dzAsym := tilemap.DragMargins(0.9, 0.3, 0.6, 0.6) // 0.9+0.3=1.2 -> 0.75, 0.25 -> originX=-0.25
	if !(math.Abs(float64(dzAsym.Size.Width-1)) <= 1e-5) || !(math.Abs(float64(dzAsym.Origin.X-(-0.25))) <= 1e-5) ||
		!(math.Abs(float64(dzAsym.Size.Height-1)) <= 1e-5) || !(math.Abs(float64(dzAsym.Origin.Y)) <= 1e-5) {
		t.Fatalf("DragMargins(0.9, 0.3, 0.6, 0.6) = %+v", dzAsym)
	}
}

func TestCameraRigBoundsNilTransitionsAndSmallBoundsCentering(t *testing.T) {
	dt := time.Second / 60

	// Start unbounded, then assign Bounds -> LimitSpeed eases smoothly without snapping.
	cam := &tilemap.Camera{X: 100, Y: 100, Zoom: 1, Width: 320, Height: 180}
	rig := &tilemap.CameraRig{
		Camera:        cam,
		PositionSpeed: 0,
		LimitSpeed:    6,
	}
	rig.Step(core.Point{X: 100, Y: 100}, core.Point{}, 0, dt)
	if cam.X != 100 || cam.Y != 100 {
		t.Fatalf("unbounded pos = (%g, %g), want (100, 100)", cam.X, cam.Y)
	}

	// Nil -> non-nil Bounds smaller than view (width 100 < 320, height 80 < 180 -> centers at 750, 240).
	smallRoom := core.Bounds{Origin: core.Point{X: 700, Y: 200}, Size: core.Size{Width: 100, Height: 80}}
	cam.Bounds = &smallRoom
	rig.Step(core.Point{X: 100, Y: 100}, core.Point{}, 0, dt)
	if !(cam.X > 100) || !(cam.X < 600) || math.IsNaN(float64(cam.X)) || math.IsNaN(float64(cam.Y)) {
		t.Fatalf("first step nil->smallBounds jumped or corrupted: (%g, %g)", cam.X, cam.Y)
	}
	for range 240 {
		rig.Step(core.Point{X: 100, Y: 100}, core.Point{}, 0, dt)
	}
	if !(math.Abs(float64(cam.X-750)) <= 1e-1) || !(math.Abs(float64(cam.Y-240)) <= 1e-1) {
		t.Fatalf("converged smallBounds pos = (%g, %g), want centered (750, 240)", cam.X, cam.Y)
	}

	// Non-nil -> nil releases bounds cleanly with PositionSpeed smoothing.
	rig.PositionSpeed = 8
	cam.Bounds = nil
	rig.Step(core.Point{X: 100, Y: 100}, core.Point{}, 0, dt)
	if !(cam.X < 750) || !(cam.X > 100) || math.IsNaN(float64(cam.X)) {
		t.Fatalf("first step bounds->nil = (%g, %g), want smooth release toward (100, 100)", cam.X, cam.Y)
	}
	for range 240 {
		rig.Step(core.Point{X: 100, Y: 100}, core.Point{}, 0, dt)
	}
	if !(math.Abs(float64(cam.X-100)) <= 1e-1) || !(math.Abs(float64(cam.Y-100)) <= 1e-1) {
		t.Fatalf("after bounds->nil convergence: (%g, %g), want (100, 100)", cam.X, cam.Y)
	}
}

func TestCameraLegacyShakeAlongsideTraumaAndExtremeFrequency(t *testing.T) {
	cam := &tilemap.Camera{
		X:         50,
		Y:         50,
		Zoom:      1,
		Width:     320,
		Height:    180,
		ShakeSeed: 11,
		ShakeProfile: tilemap.ShakeProfile{
			MaxOffset: 10,
			MaxRoll:   0.05,
			Frequency: 12,
			Decay:     2,
		},
	}
	cam.Shake(8, 200*time.Millisecond)
	legacyOnly := cam.ShakeOffset()
	if legacyOnly == (core.Point{}) {
		t.Fatal("expected non-zero legacy ShakeOffset")
	}

	cam.AddTrauma(1)
	combined := cam.ShakeOffset()
	if combined == legacyOnly || cam.ShakeRoll() == 0 {
		t.Fatalf("expected trauma to add onto legacy shake: legacy=%+v combined=%+v roll=%g", legacyOnly, combined, cam.ShakeRoll())
	}

	// Cancelling legacy Shake leaves trauma active; cancelling trauma afterwards clears to exact zero.
	cam.Shake(0, 0)
	if cam.Trauma() != 1 || cam.ShakeOffset() == (core.Point{}) || cam.ShakeRoll() == 0 {
		t.Fatalf("cancelling legacy Shake disturbed trauma: trauma=%g off=%+v roll=%g", cam.Trauma(), cam.ShakeOffset(), cam.ShakeRoll())
	}
	cam.SetTrauma(0)
	if cam.ShakeOffset() != (core.Point{}) || cam.ShakeRoll() != 0 {
		t.Fatalf("after clearing both shakes: off=%+v roll=%g", cam.ShakeOffset(), cam.ShakeRoll())
	}

	// Extreme frequency and non-finite camera fields never yield NaN/Inf.
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	extremeCam := &tilemap.Camera{
		X:            0,
		Y:            0,
		Zoom:         nan,
		Width:        inf,
		Height:       nan,
		ShakeSeed:    3,
		ShakeProfile: tilemap.ShakeProfile{MaxOffset: 12, MaxRoll: 0.05, Frequency: 1e20, Decay: 1e-6},
	}
	extremeCam.AddTrauma(1)
	extremeCam.Update(1000 * time.Hour)
	off := extremeCam.ShakeOffset()
	roll := extremeCam.ShakeRoll()
	if math.IsNaN(float64(off.X)) || math.IsInf(float64(off.X), 0) ||
		math.IsNaN(float64(off.Y)) || math.IsInf(float64(off.Y), 0) ||
		math.IsNaN(float64(roll)) || math.IsInf(float64(roll), 0) {
		t.Fatalf("extreme frequency/duration produced non-finite shake: off=%+v roll=%g", off, roll)
	}
	rig := &tilemap.CameraRig{Camera: extremeCam, PositionSpeed: 8, ZoomSpeed: 8}
	rig.SetZoom(2)
	rig.Step(core.Point{X: 100, Y: 200}, core.Point{}, 0, time.Second/60)
	if math.IsNaN(float64(extremeCam.X)) || math.IsNaN(float64(extremeCam.Y)) || math.IsNaN(float64(extremeCam.Zoom)) {
		t.Fatalf("non-finite Zoom/Width/Height corrupted rig step: %+v", *extremeCam)
	}
}
