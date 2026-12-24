package scene3d_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

func TestProjectionShiftZeroMatchesSymmetricBitForBit(t *testing.T) {
	persp := scene3d.PerspectiveProjection(math3d.DegToRad(50), 16.0/9.0, 0.1, 200)
	wantPersp := math3d.Perspective(math3d.DegToRad(50), 16.0/9.0, 0.1, 200)
	if got := persp.Matrix(); got != wantPersp {
		t.Fatalf("zero-shift perspective Matrix() = %v, want bit-for-bit %v", got, wantPersp)
	}
	if got := persp.FullMatrix(); got != wantPersp {
		t.Fatalf("zero-shift perspective FullMatrix() = %v, want bit-for-bit %v", got, wantPersp)
	}

	ortho := scene3d.OrthographicProjection(8, 16.0/9.0, 0.1, 200)
	halfH := float32(4)
	halfW := halfH * (16.0 / 9.0)
	wantOrtho := math3d.Ortho(-halfW, halfW, -halfH, halfH, 0.1, 200)
	if got := ortho.Matrix(); got != wantOrtho {
		t.Fatalf("zero-shift ortho Matrix() = %v, want bit-for-bit %v", got, wantOrtho)
	}
	if got := ortho.FullMatrix(); got != wantOrtho {
		t.Fatalf("zero-shift ortho FullMatrix() = %v, want bit-for-bit %v", got, wantOrtho)
	}
}

func TestProjectionShiftNonFiniteTreatedAsZero(t *testing.T) {
	nan := float32(math.NaN())
	posInf := float32(math.Inf(1))
	negInf := float32(math.Inf(-1))

	for _, base := range []scene3d.Projection{
		scene3d.PerspectiveProjection(math3d.DegToRad(50), 16.0/9.0, 0.1, 100),
		scene3d.OrthographicProjection(6, 16.0/9.0, 0.1, 100),
	} {
		want := base.Matrix()
		for _, pair := range [][2]float32{
			{nan, 0},
			{0, nan},
			{posInf, negInf},
		} {
			p := base
			p.ShiftX, p.ShiftY = pair[0], pair[1]
			if got := p.Matrix(); got != want {
				t.Errorf("kind=%v shift=(%v, %v): Matrix() = %v, want zero-shift matrix %v", base.Kind, pair[0], pair[1], got, want)
			}
		}
	}
}

func TestProjectionShiftWorldToScreenAndScreenRay(t *testing.T) {
	viewports := []struct {
		name string
		w, h float32
	}{
		{"landscape", 640, 360},
		{"portrait", 360, 640},
		{"square", 400, 400},
	}
	shifts := []struct {
		name           string
		shiftX, shiftY float32
	}{
		{"shiftY_up", 0, 0.25},
		{"shiftX_right", 0.25, 0},
		{"shiftX_left", -0.2, 0},
		{"shift_both", 0.15, -0.2},
	}

	axisPt := math3d.Vec3{X: 0, Y: 0, Z: -10}

	for _, vp := range viewports {
		aspect := vp.w / vp.h
		maxDim := max(vp.w, vp.h)
		for _, sh := range shifts {
			cameras := []struct {
				name string
				cam  *scene3d.Camera
			}{
				{
					name: "perspective",
					cam:  scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(50), aspect, 0.1, 100),
				},
				{
					name: "orthographic",
					cam:  scene3d.NewOrthographicCamera(math3d.Vec3Zero(), 10, aspect, 0.1, 100),
				},
			}
			for _, tc := range cameras {
				t.Run(vp.name+"/"+sh.name+"/"+tc.name, func(t *testing.T) {
					cam := tc.cam
					cam.Projection.ShiftX = sh.shiftX
					cam.Projection.ShiftY = sh.shiftY

					wantX := vp.w*0.5 - sh.shiftX*maxDim
					wantY := vp.h*0.5 + sh.shiftY*maxDim

					screen, depth, visible := cam.WorldToScreen(axisPt, vp.w, vp.h)
					if !(math.Abs(float64(screen.X-wantX)) <= 1e-2) || !(math.Abs(float64(screen.Y-wantY)) <= 1e-2) {
						t.Fatalf("WorldToScreen(axisPt) = (%v, %v), want (%v, %v)", screen.X, screen.Y, wantX, wantY)
					}
					if !(depth > 0) || !(depth < 1) {
						t.Fatalf("depth = %v, want in (0, 1)", depth)
					}
					wantVisible := wantX >= 0 && wantX <= vp.w && wantY >= 0 && wantY <= vp.h
					if visible != wantVisible {
						t.Fatalf("visible = %v, want %v", visible, wantVisible)
					}

					// ScreenRay through the projected pixel must pass back through axisPt.
					ray := cam.ScreenRay(screen.X, screen.Y, vp.w, vp.h)
					// Distance from axisPt to ray line.
					toPt := axisPt.Sub(ray.Origin)
					proj := toPt.Dot(ray.Dir)
					if !(proj > 0) {
						t.Fatalf("ray does not point forward toward axisPt (proj=%v)", proj)
					}
					closest := ray.At(proj)
					if dist := closest.Sub(axisPt).Len(); !(dist <= 1e-3) {
						t.Fatalf("ScreenRay missed axisPt by %v (closest=%v, want=%v)", dist, closest, axisPt)
					}
				})
			}
		}
	}
}

func TestProjectionShiftFrustumCulling(t *testing.T) {
	const aspect = float32(16.0 / 9.0)
	const dist = float32(10)
	const shiftY = float32(0.25)

	cases := []struct {
		name       string
		unshifted  *scene3d.Camera
		halfHAtZ10 float32
	}{
		{
			name:       "perspective",
			unshifted:  scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(50), aspect, 0.1, 100),
			halfHAtZ10: dist * float32(math.Tan(float64(math3d.DegToRad(50))*0.5)),
		},
		{
			name:       "orthographic",
			unshifted:  scene3d.NewOrthographicCamera(math3d.Vec3Zero(), 10, aspect, 0.1, 100),
			halfHAtZ10: 5,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			halfH := tc.halfHAtZ10
			halfW := halfH * aspect
			dy := shiftY * 2 * max(halfW, halfH)

			shifted := *tc.unshifted
			shifted.Projection.ShiftY = shiftY

			unshiftedFrustum := tc.unshifted.Frustum()
			shiftedFrustum := shifted.Frustum()

			// Object just above the unshifted top edge, inside the shifted window.
			insideShiftedOnly := math3d.AABB{
				Min: math3d.Vec3{X: -0.2, Y: halfH + dy*0.4 - 0.2, Z: -dist - 0.2},
				Max: math3d.Vec3{X: 0.2, Y: halfH + dy*0.4 + 0.2, Z: -dist + 0.2},
			}
			if unshiftedFrustum.IntersectsAABB(insideShiftedOnly) {
				t.Fatalf("unshifted frustum should cull %+v", insideShiftedOnly)
			}
			if !shiftedFrustum.IntersectsAABB(insideShiftedOnly) {
				t.Fatalf("shifted frustum should keep %+v", insideShiftedOnly)
			}

			// Object just below the shifted bottom edge (which was inside the unshifted frustum).
			outsideShiftedBottom := math3d.AABB{
				Min: math3d.Vec3{X: -0.2, Y: -halfH + dy*0.4 - 0.2, Z: -dist - 0.2},
				Max: math3d.Vec3{X: 0.2, Y: -halfH + dy*0.4 + 0.2, Z: -dist + 0.2},
			}
			if !unshiftedFrustum.IntersectsAABB(outsideShiftedBottom) {
				t.Fatalf("unshifted frustum should keep %+v", outsideShiftedBottom)
			}
			if shiftedFrustum.IntersectsAABB(outsideShiftedBottom) {
				t.Fatalf("shifted frustum should cull %+v", outsideShiftedBottom)
			}

			// Object just above the shifted top edge is culled by both.
			outsideShiftedTop := math3d.AABB{
				Min: math3d.Vec3{X: -0.2, Y: halfH + dy + 0.5, Z: -dist - 0.2},
				Max: math3d.Vec3{X: 0.2, Y: halfH + dy + 0.9, Z: -dist + 0.2},
			}
			if shiftedFrustum.IntersectsAABB(outsideShiftedTop) {
				t.Fatalf("shifted frustum should cull %+v above top edge", outsideShiftedTop)
			}
		})
	}
}

func TestProjectionLerpShift(t *testing.T) {
	a := scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(50), 16.0/9.0, 0.1, 100)
	b := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 2}, math3d.DegToRad(50), 16.0/9.0, 0.1, 100)
	b.Projection.ShiftX = -0.2
	b.Projection.ShiftY = 0.4

	mid := a.Lerp(b, 0.5)
	if !(math.Abs(float64(mid.Projection.ShiftX-(-0.1))) <= 1e-6) {
		t.Fatalf("mid.Projection.ShiftX = %v, want -0.1", mid.Projection.ShiftX)
	}
	if !(math.Abs(float64(mid.Projection.ShiftY-0.2)) <= 1e-6) {
		t.Fatalf("mid.Projection.ShiftY = %v, want 0.2", mid.Projection.ShiftY)
	}

	// Non-finite shift on one endpoint blends from 0 rather than poisoning the interpolation.
	a.Projection.ShiftY = float32(math.NaN())
	midNaN := a.Lerp(b, 0.5)
	if !(math.Abs(float64(midNaN.Projection.ShiftY-0.2)) <= 1e-6) {
		t.Fatalf("midNaN.Projection.ShiftY = %v, want 0.2", midNaN.Projection.ShiftY)
	}
}

func TestProjectionShiftComposesWithRegion(t *testing.T) {
	const frameW, frameH = 320, 180
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 1.6, Z: 12}, math3d.DegToRad(50), frameW/float32(frameH), 0.1, 100)
	cam.Projection.ShiftX = -0.1
	cam.Projection.ShiftY = 0.25
	r := scene3d.ProjectionRegion{MinX: 0.25, MinY: 0.1, MaxX: 0.75, MaxY: 0.8}
	cam.Projection.Region = r

	pt := math3d.Vec3{X: 0.5, Y: 4, Z: 1}
	fx, fy, fz := screenOf(cam.FullViewProj(), pt, frameW, frameH)
	regionW, regionH := (r.MaxX-r.MinX)*frameW, (r.MaxY-r.MinY)*frameH
	rx, ry, rz := screenOf(cam.ViewProj(), pt, regionW, regionH)
	wantX, wantY := fx-r.MinX*frameW, fy-r.MinY*frameH
	if !(math.Abs(float64(rx-wantX)) <= 1e-3) || !(math.Abs(float64(ry-wantY)) <= 1e-3) || !(math.Abs(float64(rz-fz)) <= 1e-6) {
		t.Fatalf("shifted region pixel = (%g, %g, %g), want (%g, %g, %g)", rx, ry, rz, wantX, wantY, fz)
	}
}
