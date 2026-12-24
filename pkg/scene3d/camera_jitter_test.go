package scene3d_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

func TestProjectionJitterZeroMatchesBitForBit(t *testing.T) {
	cases := []struct {
		name string
		proj scene3d.Projection
	}{
		{"perspective", scene3d.PerspectiveProjection(math3d.DegToRad(50), 16.0/9.0, 0.1, 200)},
		{"orthographic", scene3d.OrthographicProjection(8, 16.0/9.0, 0.1, 200)},
	}
	for _, tc := range cases {
		p := tc.proj
		wantFull := p.FullMatrix()
		wantMat := p.Matrix()
		if wantMat != wantFull {
			t.Fatalf("%s zero jitter: Matrix() != FullMatrix()", tc.name)
		}

		// Explicit zero jitter via helper must stay bit-for-bit identical (no -0.0).
		p.Jitter = scene3d.ProjectionJitterFromPixels(0, 0, 320, 180)
		if p.Jitter != (math3d.Vec2{}) || math.Signbit(float64(p.Jitter.X)) || math.Signbit(float64(p.Jitter.Y)) {
			t.Fatalf("%s zero pixel jitter = %+v, want positive zero Vec2", tc.name, p.Jitter)
		}
		if got := p.Matrix(); got != wantMat {
			t.Fatalf("%s zero jitter Matrix() = %v, want bit-for-bit %v", tc.name, got, wantMat)
		}

		// With Shift and Region set, zero jitter must keep the exact same matrix bits.
		p.ShiftX, p.ShiftY = -0.1, 0.2
		p.Region = scene3d.ProjectionRegion{MinX: 0.25, MinY: 0.1, MaxX: 0.75, MaxY: 0.8}
		wantWithRegion := p.Matrix()
		p.Jitter = math3d.Vec2{}
		if got := p.Matrix(); got != wantWithRegion {
			t.Fatalf("%s zero jitter with shift+region Matrix() = %v, want %v", tc.name, got, wantWithRegion)
		}
	}
}

func TestProjectionJitterFromPixels(t *testing.T) {
	const w, h = float32(320), float32(180)

	got := scene3d.ProjectionJitterFromPixels(0.5, -0.5, w, h)
	wantX := float32(2 * 0.5 / float64(w))
	wantY := float32(-2 * (-0.5) / float64(h))
	if got.X != wantX || got.Y != wantY {
		t.Fatalf("ProjectionJitterFromPixels(0.5, -0.5, %g, %g) = %+v, want (%g, %g)", w, h, got, wantX, wantY)
	}

	// Positive Y offset shifts image down -> negative NDC Y.
	down := scene3d.ProjectionJitterFromPixels(0, 0.5, w, h)
	if down.X != 0 || !(down.Y < 0) {
		t.Fatalf("ProjectionJitterFromPixels(0, 0.5) = %+v, want X=0 and Y<0", down)
	}

	nan := float32(math.NaN())
	posInf := float32(math.Inf(1))
	negInf := float32(math.Inf(-1))

	// Invalid viewport sizes produce zero.
	for _, sz := range [][2]float32{
		{0, h},
		{w, 0},
		{-10, h},
		{w, -10},
		{nan, h},
		{w, nan},
		{posInf, h},
		{w, negInf},
	} {
		if j := scene3d.ProjectionJitterFromPixels(0.5, 0.5, sz[0], sz[1]); j != (math3d.Vec2{}) {
			t.Errorf("ProjectionJitterFromPixels(0.5, 0.5, %v, %v) = %+v, want zero", sz[0], sz[1], j)
		}
	}

	// Per-axis non-finite offsets zero only the non-finite axis.
	jNanX := scene3d.ProjectionJitterFromPixels(nan, 0.5, w, h)
	if jNanX.X != 0 || jNanX.Y != down.Y {
		t.Errorf("NaN offsetX: got %+v, want (0, %g)", jNanX, down.Y)
	}
	jInfY := scene3d.ProjectionJitterFromPixels(0.5, posInf, w, h)
	if jInfY.X != wantX || jInfY.Y != 0 {
		t.Errorf("+Inf offsetY: got %+v, want (%g, 0)", jInfY, wantX)
	}
	// Overflowing quotient is sanitized to 0.
	jOverflow := scene3d.ProjectionJitterFromPixels(math.MaxFloat32, -math.MaxFloat32, math.SmallestNonzeroFloat32, math.SmallestNonzeroFloat32)
	if jOverflow != (math3d.Vec2{}) {
		t.Errorf("overflowing jitter = %+v, want zero", jOverflow)
	}

	// Camera.SetSubPixelJitter helper (including nil safety and clearing).
	var nilCam *scene3d.Camera
	nilCam.SetSubPixelJitter(0.5, 0.5, w, h) // must not panic

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(50), w/h, 0.1, 100)
	cam.SetSubPixelJitter(0.5, -0.5, w, h)
	if cam.Projection.Jitter != got {
		t.Fatalf("SetSubPixelJitter set %+v, want %+v", cam.Projection.Jitter, got)
	}
	cam.SetSubPixelJitter(0.5, 0.5, 0, h)
	if cam.Projection.Jitter != (math3d.Vec2{}) {
		t.Fatalf("SetSubPixelJitter with zero width left %+v, want zero", cam.Projection.Jitter)
	}
}

func TestProjectionJitterWorldToScreenScreenRayAndDepth(t *testing.T) {
	const w, h = float32(320), float32(180)
	offsets := [][2]float32{
		{0.5, 0},
		{-0.5, 0},
		{0, 0.5},
		{0, -0.5},
		{0.5, 0.5},
		{-0.5, -0.5},
		{0.5, -0.5},
		{-0.5, 0.5},
	}
	points := []math3d.Vec3{
		{X: 0, Y: 0, Z: -5},
		{X: -1.1, Y: 0.7, Z: -4},
		{X: 1.4, Y: -0.6, Z: -7.5},
	}

	for name, proj := range regionTestProjections() {
		for _, withShift := range []bool{false, true} {
			p := proj
			if withShift {
				p.ShiftX, p.ShiftY = -0.1, 0.15
			}
			baseCam := &scene3d.Camera{Pos: math3d.Vec3{X: 0.3, Y: 0.4, Z: 1}, Rot: math3d.QuatIdentity(), Projection: p}
			baseCam.LookAt(math3d.Vec3{Z: -5}, math3d.Vec3Up())
			wantFullProj := baseCam.FullProjMatrix()
			wantFullVP := baseCam.FullViewProj()

			for _, off := range offsets {
				cam := *baseCam
				cam.SetSubPixelJitter(off[0], off[1], w, h)

				// FullProjMatrix and FullViewProj must remain bit-for-bit unchanged.
				if got := cam.FullProjMatrix(); got != wantFullProj {
					t.Fatalf("%s shift=%v offset=%v: FullProjMatrix changed", name, withShift, off)
				}
				if got := cam.FullViewProj(); got != wantFullVP {
					t.Fatalf("%s shift=%v offset=%v: FullViewProj changed", name, withShift, off)
				}
				// Matrix must be deterministic across repeated calls.
				if m1, m2 := cam.ProjMatrix(), cam.ProjMatrix(); m1 != m2 {
					t.Fatalf("%s shift=%v offset=%v: ProjMatrix not deterministic", name, withShift, off)
				}

				for _, pt := range points {
					baseScreen, baseDepth, baseVis := baseCam.WorldToScreen(pt, w, h)
					if !baseVis {
						t.Fatalf("%s shift=%v: test point %v not visible", name, withShift, pt)
					}
					gotScreen, gotDepth, gotVis := cam.WorldToScreen(pt, w, h)
					if !gotVis {
						t.Fatalf("%s shift=%v offset=%v: point %v unexpectedly invisible", name, withShift, off, pt)
					}
					wantX := baseScreen.X + off[0]
					wantY := baseScreen.Y + off[1]
					if !(math.Abs(float64(gotScreen.X-wantX)) <= 1e-3) || !(math.Abs(float64(gotScreen.Y-wantY)) <= 1e-3) {
						t.Errorf("%s shift=%v offset=%v pt=%v: WorldToScreen = (%g, %g), want (%g, %g)", name, withShift, off, pt, gotScreen.X, gotScreen.Y, wantX, wantY)
					}
					if !(math.Abs(float64(gotDepth-baseDepth)) <= 1e-6) {
						t.Errorf("%s shift=%v offset=%v pt=%v: depth = %g, want unchanged %g", name, withShift, off, pt, gotDepth, baseDepth)
					}

					// ScreenRay through the jittered pixel passes back through pt.
					ray := cam.ScreenRay(gotScreen.X, gotScreen.Y, w, h)
					toPt := pt.Sub(ray.Origin)
					projDist := toPt.Dot(ray.Dir)
					if !(projDist > 0) {
						t.Fatalf("%s shift=%v offset=%v pt=%v: ScreenRay does not point forward", name, withShift, off, pt)
					}
					if dist := ray.At(projDist).Sub(pt).Len(); !(dist <= 1e-3) {
						t.Errorf("%s shift=%v offset=%v pt=%v: ScreenRay missed pt by %g", name, withShift, off, pt, dist)
					}
				}
			}
		}
	}
}

func TestProjectionJitterNonFiniteTreatedAsZero(t *testing.T) {
	nan := float32(math.NaN())
	posInf := float32(math.Inf(1))
	negInf := float32(math.Inf(-1))

	for name, base := range regionTestProjections() {
		wantZero := base.Matrix()
		for _, j := range []math3d.Vec2{
			{X: nan, Y: 0},
			{X: 0, Y: nan},
			{X: posInf, Y: negInf},
		} {
			p := base
			p.Jitter = j
			if got := p.Matrix(); got != wantZero {
				t.Errorf("%s jitter %+v: Matrix() = %v, want unjittered %v", name, j, got, wantZero)
			}
		}

		// Mixed valid + non-finite keeps the valid axis.
		wantOnlyY := base
		wantOnlyY.Jitter = math3d.Vec2{Y: 0.01}
		mixed := base
		mixed.Jitter = math3d.Vec2{X: nan, Y: 0.01}
		if got, want := mixed.Matrix(), wantOnlyY.Matrix(); got != want {
			t.Errorf("%s mixed NaN X + valid Y: Matrix() = %v, want %v", name, got, want)
		}
	}
}

func TestProjectionJitterComposesWithRegionAndInvalidRegion(t *testing.T) {
	const frameW, frameH = float32(320), float32(180)
	r := scene3d.ProjectionRegion{MinX: 37.0 / 320, MinY: 21.0 / 180, MaxX: 250.0 / 320, MaxY: 160.0 / 180}
	regionW, regionH := (r.MaxX-r.MinX)*frameW, (r.MaxY-r.MinY)*frameH
	const offX, offY = float32(0.5), float32(-0.5)
	points := []math3d.Vec3{
		{X: -0.5, Y: 0.2, Z: -4},
		{X: 0.4, Y: -0.3, Z: -6},
	}

	for name, proj := range regionTestProjections() {
		fullCam := &scene3d.Camera{Pos: math3d.Vec3{X: 0.1, Y: 0.2, Z: 1}, Rot: math3d.QuatIdentity(), Projection: proj}
		fullCam.LookAt(math3d.Vec3{Z: -5}, math3d.Vec3Up())
		fullCam.SetSubPixelJitter(offX, offY, frameW, frameH)

		regionCam := *fullCam
		regionCam.Projection.Region = r

		for _, pt := range points {
			fx, fy, fz := screenOf(fullCam.ViewProj(), pt, frameW, frameH)
			rx, ry, rz := screenOf(regionCam.ViewProj(), pt, regionW, regionH)
			wantX, wantY := fx-r.MinX*frameW, fy-r.MinY*frameH
			if !(math.Abs(float64(rx-wantX)) <= 1e-3) || !(math.Abs(float64(ry-wantY)) <= 1e-3) || !(math.Abs(float64(rz-fz)) <= 1e-6) {
				t.Errorf("%s jitter+region pt %v: got (%g, %g, depth %g), want (%g, %g, depth %g)", name, pt, rx, ry, rz, wantX, wantY, fz)
			}
		}

		// An invalid region is ignored, while valid jitter still applies.
		invalidRegCam := *fullCam
		invalidRegCam.Projection.Region = scene3d.ProjectionRegion{MinX: -0.1, MaxX: 1, MaxY: 1}
		if got, want := invalidRegCam.ProjMatrix(), fullCam.ProjMatrix(); got != want {
			t.Errorf("%s invalid region with valid jitter: ProjMatrix = %v, want jittered full-frame %v", name, got, want)
		}
	}
}

func TestProjectionLerpJitter(t *testing.T) {
	a := scene3d.PerspectiveProjection(math3d.DegToRad(50), 16.0/9.0, 0.1, 100)
	b := a
	b.Jitter = math3d.Vec2{X: 0.02, Y: -0.04}

	mid := a.Lerp(b, 0.5)
	if !(math.Abs(float64(mid.Jitter.X-0.01)) <= 1e-6) || !(math.Abs(float64(mid.Jitter.Y-(-0.02))) <= 1e-6) {
		t.Fatalf("Lerp jitter = %+v, want (0.01, -0.02)", mid.Jitter)
	}

	// Non-finite jitter on one endpoint blends from 0 rather than poisoning the result.
	a.Jitter = math3d.Vec2{X: float32(math.NaN()), Y: float32(math.Inf(1))}
	midNaN := a.Lerp(b, 0.5)
	if !(math.Abs(float64(midNaN.Jitter.X-0.01)) <= 1e-6) || !(math.Abs(float64(midNaN.Jitter.Y-(-0.02))) <= 1e-6) {
		t.Fatalf("Lerp with non-finite endpoint = %+v, want (0.01, -0.02)", midNaN.Jitter)
	}
}
