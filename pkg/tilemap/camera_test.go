package tilemap_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func nearPt(a, b core.Point, tol float64) bool {
	return math.Abs(float64(a.X-b.X)) <= tol && math.Abs(float64(a.Y-b.Y)) <= tol
}

func TestCameraWorldViewRoundTrip(t *testing.T) {
	zooms := []float32{0.25, 0.5, 1, 2, 4}
	rotations := []float32{0, math.Pi / 6, math.Pi / 2, math.Pi, -1.23}
	worldPoints := []core.Point{
		{X: 0, Y: 0},
		{X: 120, Y: -85},
		{X: -340.5, Y: 210.25},
		{X: 1024, Y: 768},
	}

	for _, zoom := range zooms {
		for _, rot := range rotations {
			cam := &tilemap.Camera{
				X:        120,
				Y:        -85,
				Zoom:     zoom,
				Rotation: rot,
				Width:    640,
				Height:   360,
			}

			// Camera center always maps to the center of the view.
			centerView := cam.WorldToView(core.Point{X: core.Points(cam.X), Y: core.Points(cam.Y)})
			wantCenter := core.Point{X: 320, Y: 180}
			if !nearPt(centerView, wantCenter, 1e-3) {
				t.Fatalf("zoom=%g rot=%g: WorldToView(center) = %+v, want %+v", zoom, rot, centerView, wantCenter)
			}

			for _, wp := range worldPoints {
				vp := cam.WorldToView(wp)
				back := cam.ViewToWorld(vp)
				if !nearPt(back, wp, 1e-2) {
					t.Fatalf("zoom=%g rot=%g: ViewToWorld(WorldToView(%+v)) = %+v (via %+v)", zoom, rot, wp, back, vp)
				}
				vp2 := cam.WorldToView(back)
				if !nearPt(vp2, vp, 1e-2) {
					t.Fatalf("zoom=%g rot=%g: WorldToView(ViewToWorld(%+v)) = %+v", zoom, rot, vp, vp2)
				}
			}

			// VisibleBounds must tightly enclose all four view corners mapped into world space.
			vb := cam.VisibleBounds()
			corners := []core.Point{
				cam.ViewToWorld(core.Point{X: 0, Y: 0}),
				cam.ViewToWorld(core.Point{X: 640, Y: 0}),
				cam.ViewToWorld(core.Point{X: 0, Y: 360}),
				cam.ViewToWorld(core.Point{X: 640, Y: 360}),
			}
			minX, maxX := corners[0].X, corners[0].X
			minY, maxY := corners[0].Y, corners[0].Y
			for _, c := range corners[1:] {
				minX = min(minX, c.X)
				maxX = max(maxX, c.X)
				minY = min(minY, c.Y)
				maxY = max(maxY, c.Y)
			}
			if !(math.Abs(float64(vb.Origin.X-minX)) <= 1e-2) ||
				!(math.Abs(float64(vb.Origin.Y-minY)) <= 1e-2) ||
				!(math.Abs(float64(vb.Size.Width-(maxX-minX))) <= 1e-2) ||
				!(math.Abs(float64(vb.Size.Height-(maxY-minY))) <= 1e-2) {
				t.Fatalf("zoom=%g rot=%g: VisibleBounds=%+v, corners span [%g..%g] x [%g..%g]",
					zoom, rot, vb, minX, maxX, minY, maxY)
			}
		}
	}

	// Non-positive zoom defaults to 1.
	for _, z := range []float32{0, -2} {
		cam := &tilemap.Camera{X: 10, Y: 20, Zoom: z, Width: 100, Height: 80}
		got := cam.WorldToView(core.Point{X: 15, Y: 25})
		want := core.Point{X: 55, Y: 45}
		if !nearPt(got, want, 1e-4) {
			t.Fatalf("zoom=%g: WorldToView = %+v, want %+v", z, got, want)
		}
	}

	// Clockwise camera rotation by pi/2 moves a point to the right of the camera upward in the view.
	rotCam := &tilemap.Camera{X: 0, Y: 0, Zoom: 2, Rotation: math.Pi / 2, Width: 200, Height: 200}
	got := rotCam.WorldToView(core.Point{X: 10, Y: 0})
	want := core.Point{X: 100, Y: 80}
	if !nearPt(got, want, 1e-3) {
		t.Fatalf("clockwise pi/2 rotation: WorldToView(10, 0) = %+v, want %+v", got, want)
	}
}

func TestCameraApplyRecordsExpectedTransformOps(t *testing.T) {
	fullCam := &tilemap.Camera{
		X:        100,
		Y:        50,
		Zoom:     2,
		Rotation: math.Pi / 6,
		Width:    320,
		Height:   180,
	}
	identCam := &tilemap.Camera{Zoom: 0}
	shakeCam := &tilemap.Camera{
		X:         40,
		Y:         60,
		Zoom:      1.5,
		Width:     200,
		Height:    100,
		ShakeSeed: 7,
	}
	shakeCam.Shake(12, 200*time.Millisecond)
	shakeOff := shakeCam.ShakeOffset()

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{Children: []core.Node{
			core.Canvas{TestID: "full-got", Style: core.Style{Width: core.Pt(320), Height: core.Pt(180)}, Draw: func(d *core.Drawing, _ core.Size) {
				fullCam.Apply(d)
			}},
			core.Canvas{TestID: "full-want", Style: core.Style{Width: core.Pt(320), Height: core.Pt(180)}, Draw: func(d *core.Drawing, _ core.Size) {
				d.Translate(160, 90)
				d.Scale(2, 2)
				d.Rotate(-math.Pi / 6)
				d.Translate(-100, -50)
			}},
			core.Canvas{TestID: "ident-got", Style: core.Style{Width: core.Pt(100), Height: core.Pt(100)}, Draw: func(d *core.Drawing, _ core.Size) {
				identCam.Apply(d)
			}},
			core.Canvas{TestID: "shake-got", Style: core.Style{Width: core.Pt(200), Height: core.Pt(100)}, Draw: func(d *core.Drawing, _ core.Size) {
				shakeCam.Apply(d)
			}},
			core.Canvas{TestID: "shake-want", Style: core.Style{Width: core.Pt(200), Height: core.Pt(100)}, Draw: func(d *core.Drawing, _ core.Size) {
				d.Translate(100, 50)
				d.Scale(1.5, 1.5)
				d.Translate(-(40 + float32(shakeOff.X)), -(60 + float32(shakeOff.Y)))
			}},
		}}
	})

	sameOps(t, app.Find("full-got").Drawing, app.Find("full-want").Drawing)
	if len(app.Find("ident-got").Ops) != 0 {
		t.Fatalf("identity camera recorded %d ops, want 0", len(app.Find("ident-got").Ops))
	}
	sameOps(t, app.Find("shake-got").Drawing, app.Find("shake-want").Drawing)
}

func TestCameraFollowConvergesDeterministicallyOnLoop(t *testing.T) {
	run := func() []core.Point {
		cam := &tilemap.Camera{
			X:      0,
			Y:      0,
			Zoom:   1,
			Width:  100,
			Height: 80,
		}
		target := core.Point{X: 300, Y: -150}
		var trail []core.Point
		l := &gameloop.Loop{
			Rate: 60,
			Update: func(dt time.Duration) {
				cam.Follow(target, 8, dt)
				trail = append(trail, core.Point{X: core.Points(cam.X), Y: core.Points(cam.Y)})
			},
		}
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			l.Run(cx)
			return core.View{}
		})
		app.Advance(2 * time.Second)
		return trail
	}

	trailA := run()
	trailB := run()
	if len(trailA) != 120 || len(trailB) != 120 {
		t.Fatalf("got %d and %d steps, want 120", len(trailA), len(trailB))
	}

	target := core.Point{X: 300, Y: -150}
	prevDist := math.Inf(1)
	for i := range trailA {
		if trailA[i] != trailB[i] {
			t.Fatalf("step %d: non-deterministic follow %+v != %+v", i, trailA[i], trailB[i])
		}
		d := math.Hypot(float64(trailA[i].X-target.X), float64(trailA[i].Y-target.Y))
		if !(d <= prevDist) {
			t.Fatalf("step %d: distance increased from %g to %g", i, prevDist, d)
		}
		prevDist = d
	}
	if !(prevDist <= 1e-3) {
		t.Fatalf("after 2s: distance to target is %g, want <= 1e-3 (pos=%+v)", prevDist, trailA[len(trailA)-1])
	}

	// smoothing <= 0 snaps immediately and clamps to Bounds.
	bounds := core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 400, Height: 300}}
	snapCam := &tilemap.Camera{X: 100, Y: 100, Zoom: 1, Width: 100, Height: 80, Bounds: &bounds}
	snapCam.Follow(core.Point{X: 999, Y: -50}, 0, 16*time.Millisecond)
	if snapCam.X != 350 || snapCam.Y != 40 {
		t.Fatalf("snap+clamp pos = (%g, %g), want (350, 40)", snapCam.X, snapCam.Y)
	}
}

func TestCameraClampBounds(t *testing.T) {
	bounds := core.Bounds{
		Origin: core.Point{X: -100, Y: -50},
		Size:   core.Size{Width: 1000, Height: 600},
	}

	// Normal and zoomed cameras never let VisibleBounds escape Bounds.
	for _, tc := range []struct {
		name       string
		zoom       float32
		rot        float32
		tryX, tryY float32
	}{
		{"top-left zoom 1", 1, 0, -500, -500},
		{"bottom-right zoom 1", 1, 0, 2000, 2000},
		{"top-left zoom 2", 2, 0, -500, -500},
		{"bottom-right zoom 2", 2, 0, 2000, 2000},
		{"top-left zoom 0.5", 0.5, 0, -500, -500},
		{"bottom-right zoom 0.5", 0.5, 0, 2000, 2000},
		{"rotated top-left", 1.5, math.Pi / 4, -500, -500},
		{"rotated bottom-right", 1.5, math.Pi / 4, 2000, 2000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cam := &tilemap.Camera{
				X:        tc.tryX,
				Y:        tc.tryY,
				Zoom:     tc.zoom,
				Rotation: tc.rot,
				Width:    200,
				Height:   120,
				Bounds:   &bounds,
			}
			cam.Clamp()
			vb := cam.VisibleBounds()
			const eps = 1e-3
			if !(float64(vb.Origin.X) >= float64(bounds.Origin.X)-eps) ||
				!(float64(vb.Origin.Y) >= float64(bounds.Origin.Y)-eps) ||
				!(float64(vb.Origin.X+vb.Size.Width) <= float64(bounds.Origin.X+bounds.Size.Width)+eps) ||
				!(float64(vb.Origin.Y+vb.Size.Height) <= float64(bounds.Origin.Y+bounds.Size.Height)+eps) {
				t.Fatalf("VisibleBounds %+v escaped Bounds %+v (cam at %g,%g)", vb, bounds, cam.X, cam.Y)
			}
		})
	}

	// World smaller than view on both axes centers on Bounds.
	small := core.Bounds{
		Origin: core.Point{X: 20, Y: 40},
		Size:   core.Size{Width: 100, Height: 60},
	}
	cam := &tilemap.Camera{X: -999, Y: 999, Zoom: 1, Width: 320, Height: 240, Bounds: &small}
	cam.Clamp()
	if cam.X != 70 || cam.Y != 70 {
		t.Fatalf("small world centered at (%g, %g), want (70, 70)", cam.X, cam.Y)
	}

	// Zooming out so the view becomes larger than Bounds also centers on Bounds.
	camZoomOut := &tilemap.Camera{X: 800, Y: 500, Zoom: 0.25, Width: 400, Height: 300, Bounds: &bounds}
	camZoomOut.Clamp()
	if camZoomOut.X != 400 || camZoomOut.Y != 250 {
		t.Fatalf("zoomed-out world centered at (%g, %g), want (400, 250)", camZoomOut.X, camZoomOut.Y)
	}

	// World smaller on X only: X centers, Y clamps.
	tall := core.Bounds{
		Origin: core.Point{X: 10, Y: 0},
		Size:   core.Size{Width: 100, Height: 500},
	}
	camTall := &tilemap.Camera{X: 999, Y: 999, Zoom: 1, Width: 200, Height: 100, Bounds: &tall}
	camTall.Clamp()
	if camTall.X != 60 || camTall.Y != 450 {
		t.Fatalf("tall world clamped to (%g, %g), want (60, 450)", camTall.X, camTall.Y)
	}
}

func TestCameraShakeOffsetsAndReturnsToExactZero(t *testing.T) {
	runShake := func(seed uint64) []core.Point {
		cam := &tilemap.Camera{
			X:         100,
			Y:         100,
			Zoom:      1,
			Width:     320,
			Height:    180,
			ShakeSeed: seed,
		}
		cam.Shake(16, 200*time.Millisecond)
		offsets := []core.Point{cam.ShakeOffset()}

		l := &gameloop.Loop{
			Rate: 100, // 10ms per step
			Update: func(dt time.Duration) {
				cam.Update(dt)
				offsets = append(offsets, cam.ShakeOffset())
			},
		}
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			l.Run(cx)
			return core.View{}
		})
		// 300ms = 30 steps: steps 0..19 are within 200ms, steps 20..30 are at/after 200ms.
		app.Advance(300 * time.Millisecond)

		// Round-trip still holds during/after shake.
		p := core.Point{X: 123, Y: 456}
		if back := cam.ViewToWorld(cam.WorldToView(p)); !nearPt(back, p, 1e-3) {
			t.Fatalf("post-shake round-trip failed: %+v -> %+v", p, back)
		}
		return offsets
	}

	a := runShake(42)
	b := runShake(42)
	c := runShake(99)

	if len(a) != 31 {
		t.Fatalf("recorded %d shake samples, want 31", len(a))
	}

	// Deterministic for same seed.
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("step %d: non-deterministic shake %+v != %+v", i, a[i], b[i])
		}
	}
	if a[0] == c[0] {
		t.Fatalf("different seeds produced identical initial shake offset %+v", a[0])
	}

	// Non-zero and bounded during duration (samples 0..19 correspond to 0ms..190ms).
	for i := 0; i < 20; i++ {
		mag := math.Hypot(float64(a[i].X), float64(a[i].Y))
		if mag == 0 {
			t.Fatalf("step %d (elapsed %dms): shake offset was 0 during duration", i, i*10)
		}
		if !(mag <= 16+1e-3) {
			t.Fatalf("step %d: shake magnitude %g exceeded intensity 16", i, mag)
		}
	}

	// Exact (0, 0) at and after duration (samples 20..30 correspond to 200ms..300ms).
	for i := 20; i < len(a); i++ {
		if a[i].X != 0 || a[i].Y != 0 {
			t.Fatalf("step %d (elapsed %dms): shake offset = %+v, want exact (0, 0)", i, i*10, a[i])
		}
	}

	// Shake with non-positive intensity or duration cancels immediately to exact (0, 0).
	cam := &tilemap.Camera{ShakeSeed: 5}
	cam.Shake(10, time.Second)
	if cam.ShakeOffset() == (core.Point{}) {
		t.Fatal("expected non-zero shake offset immediately after Shake")
	}
	cam.Shake(0, time.Second)
	if off := cam.ShakeOffset(); off.X != 0 || off.Y != 0 {
		t.Fatalf("after cancel: ShakeOffset = %+v, want exact (0, 0)", off)
	}
}

func TestCameraParallaxScalesPositionAndShake(t *testing.T) {
	cam := &tilemap.Camera{
		X:         120,
		Y:         -80,
		Zoom:      2,
		Rotation:  math.Pi / 8,
		Width:     320,
		Height:    180,
		ShakeSeed: 9,
	}
	cam.Shake(10, 200*time.Millisecond)
	shake := cam.ShakeOffset()

	p := cam.Parallax(0.5, 0.25)
	wantX := (120 + float32(shake.X)) * 0.5
	wantY := (-80 + float32(shake.Y)) * 0.25
	if !(math.Abs(float64(p.X-wantX)) <= 1e-4) || !(math.Abs(float64(p.Y-wantY)) <= 1e-4) {
		t.Fatalf("Parallax(0.5, 0.25) pos = (%g, %g), want (%g, %g)", p.X, p.Y, wantX, wantY)
	}
	if p.Zoom != cam.Zoom || p.Rotation != cam.Rotation || p.Width != cam.Width || p.Height != cam.Height {
		t.Fatalf("Parallax did not preserve zoom/rotation/size: %+v vs %+v", p, *cam)
	}
	if p.ShakeOffset() != (core.Point{}) {
		t.Fatalf("Parallax camera should have shake baked into X/Y with zero residual shake: %+v", p.ShakeOffset())
	}

	var nilCam *tilemap.Camera
	if got := nilCam.Parallax(0.5, 0.5); got != (tilemap.Camera{}) {
		t.Fatalf("nil Camera.Parallax = %+v, want zero Camera", got)
	}
}

func TestCameraInterpolatedPose(t *testing.T) {
	c := &tilemap.Camera{X: 1, Y: 2, Rotation: 0.5}
	if x, y, r := c.InterpolatedPose(0.5); x != 1 || y != 2 || r != 0.5 {
		t.Fatalf("pose before BeginStep = %v, %v, %v, want the current pose", x, y, r)
	}
	c.BeginStep()
	c.X, c.Y = 11, -8
	for _, tc := range []struct{ alpha, x, y float32 }{{-1, 1, 2}, {0, 1, 2}, {0.5, 6, -3}, {1, 11, -8}, {2, 11, -8}} {
		if x, y, _ := c.InterpolatedPose(tc.alpha); x != tc.x || y != tc.y {
			t.Errorf("alpha %v: position = %v, %v, want %v, %v", tc.alpha, x, y, tc.x, tc.y)
		}
	}
	if c.X != 11 || c.Y != -8 {
		t.Fatalf("InterpolatedPose changed the camera to %v, %v", c.X, c.Y)
	}

	// Turning from just below +π to just above -π is a small step across the wrap, not a turn of almost 2π.
	c.Rotation = math.Pi - 0.1
	c.BeginStep()
	c.Rotation = -math.Pi + 0.1
	_, _, r := c.InterpolatedPose(0.5)
	if d := math.Remainder(float64(r)-math.Pi, 2*math.Pi); !(math.Abs(d) <= 1e-5) {
		t.Fatalf("rotation halfway across the wrap = %v, want ±π", r)
	}

	c.ResetInterpolation()
	if x, y, r := c.InterpolatedPose(0); x != c.X || y != c.Y || r != c.Rotation {
		t.Fatalf("pose after ResetInterpolation = %v, %v, %v, want the current pose", x, y, r)
	}
}

func TestCameraZoomAtAndZoomByInvariance(t *testing.T) {
	viewPoints := []core.Point{
		{X: 0, Y: 0},
		{X: 45, Y: 130},
		{X: 160, Y: 90},
		{X: 280, Y: 15},
		{X: 319.5, Y: 179.25},
	}
	rotations := []float32{0, math.Pi / 6, math.Pi / 2, -1.1}
	initialZooms := []float32{0, 0.5, 1, 2.5}
	targetZooms := []float32{0.5, 1.5, 3.5}

	for _, rot := range rotations {
		for _, initZ := range initialZooms {
			for _, targetZ := range targetZooms {
				for _, vp := range viewPoints {
					cam := &tilemap.Camera{
						X:        120,
						Y:        -75,
						Zoom:     initZ,
						Rotation: rot,
						Width:    320,
						Height:   180,
					}
					before := cam.ViewToWorld(vp)
					cam.ZoomAt(vp, targetZ)
					if cam.Zoom != targetZ {
						t.Fatalf("rot=%g initZ=%g targetZ=%g: Zoom = %g, want %g", rot, initZ, targetZ, cam.Zoom, targetZ)
					}
					after := cam.ViewToWorld(vp)
					if !nearPt(before, after, 1e-3) {
						t.Fatalf("ZoomAt(rot=%g initZ=%g targetZ=%g vp=%+v): world shifted from %+v to %+v",
							rot, initZ, targetZ, vp, before, after)
					}
				}
			}
		}
	}

	// ZoomBy keeps anchor invariant across repeated relative zooms with rotation.
	cam := &tilemap.Camera{X: 50, Y: 40, Zoom: 1.5, Rotation: math.Pi / 5, Width: 400, Height: 200}
	anchorVP := core.Point{X: 90, Y: 140}
	before := cam.ViewToWorld(anchorVP)
	cam.ZoomBy(anchorVP, 2)
	if !(math.Abs(float64(cam.Zoom-3)) <= 1e-5) {
		t.Fatalf("ZoomBy(2) Zoom = %g, want 3", cam.Zoom)
	}
	if after := cam.ViewToWorld(anchorVP); !nearPt(before, after, 1e-3) {
		t.Fatalf("ZoomBy(2) shifted anchor from %+v to %+v", before, after)
	}
	cam.ZoomBy(anchorVP, 0.5)
	if !(math.Abs(float64(cam.Zoom-1.5)) <= 1e-5) {
		t.Fatalf("ZoomBy(0.5) Zoom = %g, want 1.5", cam.Zoom)
	}
	if after := cam.ViewToWorld(anchorVP); !nearPt(before, after, 1e-3) {
		t.Fatalf("ZoomBy(0.5) shifted anchor from %+v to %+v", before, after)
	}

	// ZoomAt clamps inside Bounds when zooming out near an edge.
	bounds := core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 400, Height: 200}}
	bounded := &tilemap.Camera{X: 60, Y: 60, Zoom: 4, Width: 200, Height: 100, Bounds: &bounds}
	bounded.ZoomAt(core.Point{X: 10, Y: 10}, 1)
	vb := bounded.VisibleBounds()
	const eps = 1e-3
	if !(float64(vb.Origin.X) >= -eps) || !(float64(vb.Origin.Y) >= -eps) ||
		!(float64(vb.Origin.X+vb.Size.Width) <= 400+eps) || !(float64(vb.Origin.Y+vb.Size.Height) <= 200+eps) {
		t.Fatalf("bounded ZoomAt escaped Bounds: VisibleBounds=%+v", vb)
	}

	// Invalid / non-positive / non-finite / nil inputs are safe no-ops.
	var nilCam *tilemap.Camera
	nilCam.ZoomAt(core.Point{X: 10, Y: 10}, 2)
	nilCam.ZoomBy(core.Point{X: 10, Y: 10}, 2)

	guard := &tilemap.Camera{X: 10, Y: 20, Zoom: 2, Width: 200, Height: 100}
	nan := float32(math.NaN())
	pinf := float32(math.Inf(1))
	ninf := float32(math.Inf(-1))
	for _, bad := range []float32{0, -1, nan, pinf, ninf} {
		guard.ZoomAt(core.Point{X: 50, Y: 50}, bad)
		guard.ZoomBy(core.Point{X: 50, Y: 50}, bad)
	}
	guard.ZoomAt(core.Point{X: core.Points(nan), Y: 50}, 3)
	guard.ZoomAt(core.Point{X: 50, Y: core.Points(pinf)}, 3)
	guard.ZoomBy(core.Point{X: core.Points(ninf), Y: 50}, 2)
	if guard.X != 10 || guard.Y != 20 || guard.Zoom != 2 {
		t.Fatalf("invalid ZoomAt/ZoomBy mutated camera to (%g, %g, %g)", guard.X, guard.Y, guard.Zoom)
	}
}

func TestCameraInterpolatedZoom(t *testing.T) {
	var nilCam *tilemap.Camera
	if z := nilCam.InterpolatedZoom(0.5); z != 1 {
		t.Fatalf("nil InterpolatedZoom = %g, want 1", z)
	}

	// Before BeginStep, returns effective zoom (0 -> 1).
	c := &tilemap.Camera{Zoom: 0}
	if z := c.InterpolatedZoom(0.5); z != 1 {
		t.Fatalf("zero-zoom before BeginStep = %g, want 1", z)
	}
	// BeginStep records effective zoom 1 even when c.Zoom == 0.
	c.BeginStep()
	c.Zoom = 3
	for _, tc := range []struct {
		alpha float32
		want  float32
	}{
		{-1, 1},
		{0, 1},
		{0.25, 1.5},
		{0.5, 2},
		{1, 3},
		{2, 3},
		{float32(math.Inf(-1)), 1},
		{float32(math.Inf(1)), 3},
		{float32(math.NaN()), 3},
	} {
		got := c.InterpolatedZoom(tc.alpha)
		if !(math.Abs(float64(got-tc.want)) <= 1e-5) {
			t.Errorf("InterpolatedZoom(%v) = %g, want %g", tc.alpha, got, tc.want)
		}
	}
	if c.Zoom != 3 {
		t.Fatalf("InterpolatedZoom mutated camera Zoom to %g", c.Zoom)
	}

	// ResetInterpolation snaps previous zoom to current zoom.
	c.ResetInterpolation()
	if got := c.InterpolatedZoom(0); got != 3 {
		t.Fatalf("InterpolatedZoom(0) after ResetInterpolation = %g, want 3", got)
	}

	// CameraRig.Snap also resets zoom interpolation via ResetInterpolation.
	rig := &tilemap.CameraRig{Camera: c}
	rig.SetZoom(4)
	rig.Snap(core.Point{X: 10, Y: 20}, 0)
	if got := c.InterpolatedZoom(0); got != 4 {
		t.Fatalf("InterpolatedZoom(0) after CameraRig.Snap = %g, want 4", got)
	}
}

func TestCameraPixelSnapAndSubpixelOffset(t *testing.T) {
	var nilCam *tilemap.Camera
	if off := nilCam.SubpixelOffset(); off != (core.Point{}) {
		t.Fatalf("nil SubpixelOffset = %+v, want (0, 0)", off)
	}

	unsnapped := &tilemap.Camera{X: 100.3, Y: 50.7, Zoom: 2, Width: 320, Height: 180}
	if off := unsnapped.SubpixelOffset(); off != (core.Point{}) {
		t.Fatalf("PixelSnap=false SubpixelOffset = %+v, want (0, 0)", off)
	}

	cases := []struct {
		name      string
		x, y      float32
		zoom, rot float32
		w, h      float32
		shake     bool
	}{
		{"unit fractional", 100.3, 50.7, 1, 0, 320, 180, false},
		{"odd viewport", 10.0, 20.0, 1, 0, 321, 181, false},
		{"zoomed 2x", 100.3, 50.2, 2, 0, 320, 180, false},
		{"zoomed 1.5x rotated", 42.65, -18.35, 1.5, math.Pi / 6, 320, 180, false},
		{"shaken with trauma", 80.25, 30.8, 2, 0.2, 320, 180, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rawCam := &tilemap.Camera{
				X:         tc.x,
				Y:         tc.y,
				Zoom:      tc.zoom,
				Rotation:  tc.rot,
				Width:     tc.w,
				Height:    tc.h,
				ShakeSeed: 77,
			}
			snapCam := &tilemap.Camera{
				X:         tc.x,
				Y:         tc.y,
				Zoom:      tc.zoom,
				Rotation:  tc.rot,
				Width:     tc.w,
				Height:    tc.h,
				ShakeSeed: 77,
				PixelSnap: true,
			}
			if tc.shake {
				rawCam.Shake(6, 200*time.Millisecond)
				rawCam.AddTrauma(0.5)
				snapCam.Shake(6, 200*time.Millisecond)
				snapCam.AddTrauma(0.5)
			}

			// 1. SubpixelOffset strictly in [-0.5, 0.5].
			sub := snapCam.SubpixelOffset()
			if !(float64(sub.X) >= -0.5-1e-6) || !(float64(sub.X) <= 0.5+1e-6) ||
				!(float64(sub.Y) >= -0.5-1e-6) || !(float64(sub.Y) <= 0.5+1e-6) {
				t.Fatalf("SubpixelOffset = %+v, want both axes in [-0.5, 0.5]", sub)
			}

			// 2. Apply records exact integer DrawTranslate op.
			var d core.Drawing
			snapCam.Apply(&d)
			for _, op := range d.Ops {
				if op.Kind == core.DrawTranslate {
					if math.Floor(float64(op.X)) != float64(op.X) || math.Floor(float64(op.Y)) != float64(op.Y) {
						t.Fatalf("PixelSnap Apply recorded non-integer DrawTranslate(%g, %g)", op.X, op.Y)
					}
				}
			}

			// 3. WorldToView(p) + SubpixelOffset() == rawCam.WorldToView(p), and ViewToWorld round-trips cleanly.
			for _, wp := range []core.Point{{X: 0, Y: 0}, {X: 16, Y: 32}, {X: -24.5, Y: 71.25}} {
				sv := snapCam.WorldToView(wp)
				rv := rawCam.WorldToView(wp)
				recovered := core.Point{X: sv.X + sub.X, Y: sv.Y + sub.Y}
				if !nearPt(recovered, rv, 1e-3) {
					t.Fatalf("wp=%+v: snapped(%+v)+sub(%+v)=%+v != raw(%+v)", wp, sv, sub, recovered, rv)
				}
				back := snapCam.ViewToWorld(sv)
				if !nearPt(back, wp, 1e-2) {
					t.Fatalf("PixelSnap round-trip ViewToWorld(WorldToView(%+v)) = %+v", wp, back)
				}
			}

			// 4. VisibleBounds tightly encloses the four snapped view corners.
			vb := snapCam.VisibleBounds()
			corners := []core.Point{
				snapCam.ViewToWorld(core.Point{X: 0, Y: 0}),
				snapCam.ViewToWorld(core.Point{X: core.Points(tc.w), Y: 0}),
				snapCam.ViewToWorld(core.Point{X: 0, Y: core.Points(tc.h)}),
				snapCam.ViewToWorld(core.Point{X: core.Points(tc.w), Y: core.Points(tc.h)}),
			}
			minX, maxX := corners[0].X, corners[0].X
			minY, maxY := corners[0].Y, corners[0].Y
			for _, c := range corners[1:] {
				minX = min(minX, c.X)
				maxX = max(maxX, c.X)
				minY = min(minY, c.Y)
				maxY = max(maxY, c.Y)
			}
			if !(math.Abs(float64(vb.Origin.X-minX)) <= 1e-2) ||
				!(math.Abs(float64(vb.Origin.Y-minY)) <= 1e-2) ||
				!(math.Abs(float64(vb.Size.Width-(maxX-minX))) <= 1e-2) ||
				!(math.Abs(float64(vb.Size.Height-(maxY-minY))) <= 1e-2) {
				t.Fatalf("PixelSnap VisibleBounds=%+v, corners span [%g..%g] x [%g..%g]",
					vb, minX, maxX, minY, maxY)
			}

			// 5. Parallax propagates PixelSnap.
			if p := snapCam.Parallax(0.5, 0.5); !p.PixelSnap {
				t.Fatal("Parallax did not propagate PixelSnap=true")
			}
		})
	}
}

func TestCameraZoomAndPixelSnapEdgeRegressions(t *testing.T) {
	// 1. ZoomBy when cam.Zoom == 0 treats effective zoom as 1 and keeps anchor invariant.
	zeroZoom := &tilemap.Camera{X: 30, Y: -20, Zoom: 0, Rotation: math.Pi / 8, Width: 200, Height: 100}
	vp := core.Point{X: 40, Y: 75}
	before := zeroZoom.ViewToWorld(vp)
	zeroZoom.ZoomBy(vp, 2)
	if zeroZoom.Zoom != 2 {
		t.Fatalf("ZoomBy on Zoom==0: Zoom = %g, want 2", zeroZoom.Zoom)
	}
	if after := zeroZoom.ViewToWorld(vp); !nearPt(before, after, 1e-3) {
		t.Fatalf("ZoomBy on Zoom==0 shifted anchor from %+v to %+v", before, after)
	}

	// 2. ZoomAt / ZoomBy with PixelSnap: true keeps WorldToView(wp) + SubpixelOffset()
	// invariant and accumulates zero drift across repeated zoom-in/zoom-out cycles.
	snap := &tilemap.Camera{X: 120.3, Y: -45.7, Zoom: 1, Rotation: 0.35, Width: 320, Height: 180, PixelSnap: true}
	origX, origY, origZ := snap.X, snap.Y, snap.Zoom
	anchorVP := core.Point{X: 85, Y: 130}
	// True un-snapped world point under anchorVP (obtained from matching unsnapped camera).
	rawRef := *snap
	rawRef.PixelSnap = false
	wp := rawRef.ViewToWorld(anchorVP)

	for range 10 {
		snap.ZoomBy(anchorVP, 1.25)
		gotV := snap.WorldToView(wp)
		sub := snap.SubpixelOffset()
		recovered := core.Point{X: gotV.X + sub.X, Y: gotV.Y + sub.Y}
		if !nearPt(recovered, anchorVP, 1e-2) {
			t.Fatalf("PixelSnap ZoomBy(1.25): WorldToView+SubpixelOffset = %+v, want %+v", recovered, anchorVP)
		}
	}
	for range 10 {
		snap.ZoomBy(anchorVP, 0.8)
	}
	if !(math.Abs(float64(snap.X-origX)) <= 1e-2) || !(math.Abs(float64(snap.Y-origY)) <= 1e-2) || !(math.Abs(float64(snap.Zoom-origZ)) <= 1e-3) {
		t.Fatalf("PixelSnap repeated ZoomBy drifted: got (%g, %g, %g), want (%g, %g, %g)",
			snap.X, snap.Y, snap.Zoom, origX, origY, origZ)
	}

	// 3. SubpixelOffset exact .5 tie-break (math.Round rounds half away from zero) and -0.0 normalization.
	// rawX = W/2 - X = 0 - (-2.5) = +2.5 -> snap = 3, rem = -0.5.
	// rawY = H/2 - Y = 0 - (+2.5) = -2.5 -> snap = -3, rem = +0.5.
	tieCam := &tilemap.Camera{X: -2.5, Y: 2.5, Zoom: 1, Width: 0, Height: 0, PixelSnap: true}
	tieOff := tieCam.SubpixelOffset()
	if tieOff.X != -0.5 || tieOff.Y != 0.5 {
		t.Fatalf("SubpixelOffset tie-break (±2.5) = %+v, want (-0.5, 0.5)", tieOff)
	}
	// Exact integer raw origin produces +0.0 (never -0.0).
	negZero := float32(math.Copysign(0, -1))
	zeroOffCam := &tilemap.Camera{X: negZero, Y: 4, Zoom: 1, Width: 0, Height: 8, PixelSnap: true}
	zOff := zeroOffCam.SubpixelOffset()
	if zOff.X != 0 || zOff.Y != 0 || math.Signbit(float64(zOff.X)) || math.Signbit(float64(zOff.Y)) {
		t.Fatalf("SubpixelOffset zero normalization = %+v (signbits %v, %v), want (+0, +0)",
			zOff, math.Signbit(float64(zOff.X)), math.Signbit(float64(zOff.Y)))
	}

	// 4. ZoomAt partial-mutation guard: non-finite camera fields and float32 overflow (1e-37)
	// must leave Zoom, X, and Y completely untouched.
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	for _, tc := range []struct {
		name string
		cam  tilemap.Camera
		vp   core.Point
		zoom float32
	}{
		{"nan X", tilemap.Camera{X: nan, Y: 10, Zoom: 2, Width: 100, Height: 100}, core.Point{X: 20, Y: 30}, 4},
		{"inf Rotation", tilemap.Camera{X: 10, Y: 20, Zoom: 2, Rotation: inf, Width: 100, Height: 100}, core.Point{X: 20, Y: 30}, 4},
		{"nan Width", tilemap.Camera{X: 10, Y: 20, Zoom: 2, Width: nan, Height: 100}, core.Point{X: 20, Y: 30}, 4},
		{"float32 overflow 1e-37", tilemap.Camera{X: 10, Y: 20, Zoom: 2, Width: 200, Height: 100}, core.Point{X: 1000, Y: 1000}, 1e-37},
	} {
		t.Run(tc.name, func(t *testing.T) {
			orig := tc.cam
			tc.cam.ZoomAt(tc.vp, tc.zoom)
			if tc.cam.Zoom != orig.Zoom {
				t.Fatalf("ZoomAt mutated Zoom from %g to %g on invalid/overflow state", orig.Zoom, tc.cam.Zoom)
			}
			if !math.IsNaN(float64(orig.X)) && tc.cam.X != orig.X {
				t.Fatalf("ZoomAt mutated X from %g to %g on invalid/overflow state", orig.X, tc.cam.X)
			}
			if !math.IsNaN(float64(orig.Y)) && tc.cam.Y != orig.Y {
				t.Fatalf("ZoomAt mutated Y from %g to %g on invalid/overflow state", orig.Y, tc.cam.Y)
			}
		})
	}
}
