package scene3d_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

func regionTestProjections() map[string]scene3d.Projection {
	return map[string]scene3d.Projection{
		"perspective":  scene3d.PerspectiveProjection(math3d.DegToRad(50), 16.0/9, 0.1, 100),
		"orthographic": scene3d.OrthographicProjection(6, 16.0/9, 0.1, 100),
	}
}

func TestProjectionRegionFullFrameKeepsMatrix(t *testing.T) {
	for name, p := range regionTestProjections() {
		want := p.FullMatrix()
		for _, r := range []scene3d.ProjectionRegion{{}, scene3d.FullRegion()} {
			p.Region = r
			if got := p.Matrix(); got != want {
				t.Errorf("%s with region %+v: Matrix = %v, want the full-frame matrix %v", name, r, got, want)
			}
		}
	}
	if got, want := scene3d.PerspectiveProjection(1, 2, 0.5, 50).FullMatrix(), math3d.Perspective(1, 2, 0.5, 50); got != want {
		t.Errorf("FullMatrix = %v, want math3d.Perspective %v", got, want)
	}
}

// screenOf projects world through viewProj into pixels of a w x h image with a top-left origin, as WorldToScreen does.
func screenOf(viewProj math3d.Mat4, world math3d.Vec3, w, h float32) (x, y, depth float32) {
	clip := viewProj.MulVec4(world.Vec4(1))
	return (clip.X/clip.W + 1) * 0.5 * w, (1 - clip.Y/clip.W) * 0.5 * h, clip.Z / clip.W
}

func TestProjectionRegionMatchesFullFrame(t *testing.T) {
	const frameW, frameH = 320, 180
	regions := []scene3d.ProjectionRegion{
		{MinX: 0, MinY: 0, MaxX: 0.5, MaxY: 0.5},                                   // top-left quadrant
		{MinX: 0.5, MinY: 0.5, MaxX: 1, MaxY: 1},                                   // bottom-right quadrant
		{MinX: 0, MinY: 0.25, MaxX: 0.3, MaxY: 0.75},                               // touches the left edge
		{MinX: 0.7, MinY: 0.1, MaxX: 1, MaxY: 0.4},                                 // touches the right edge
		{MinX: 0.2, MinY: 0, MaxX: 0.9, MaxY: 0.2},                                 // touches the top edge, wide
		{MinX: 0.4, MinY: 0.6, MaxX: 0.5, MaxY: 1},                                 // touches the bottom edge, tall
		{MinX: 37.0 / 320, MinY: 21.0 / 180, MaxX: 250.0 / 320, MaxY: 160.0 / 180}, // odd-sized
	}
	points := []math3d.Vec3{{X: -1, Y: 0.5, Z: -4}, {X: 1.2, Y: -0.3, Z: -6}, {X: 0.3, Y: 1.1, Z: -3}, {X: -2.5, Y: -1.4, Z: -9}}
	for name, p := range regionTestProjections() {
		cam := &scene3d.Camera{Pos: math3d.Vec3{X: 0.2, Y: 0.4, Z: 1}, Rot: math3d.QuatIdentity(), Projection: p}
		cam.LookAt(math3d.Vec3{Z: -5}, math3d.Vec3Up())
		for _, r := range regions {
			cam.Projection.Region = r
			full := cam.FullViewProj()
			region := cam.ViewProj()
			regionW, regionH := (r.MaxX-r.MinX)*frameW, (r.MaxY-r.MinY)*frameH
			for _, pt := range points {
				fx, fy, fz := screenOf(full, pt, frameW, frameH)
				rx, ry, rz := screenOf(region, pt, regionW, regionH)
				wantX, wantY := fx-r.MinX*frameW, fy-r.MinY*frameH
				if !(math.Abs(float64(rx-wantX)) <= 1e-3) || !(math.Abs(float64(ry-wantY)) <= 1e-3) || !(math.Abs(float64(rz-fz)) <= 1e-6) {
					t.Errorf("%s region %+v point %v: region pixel (%g, %g, depth %g), want the full-frame pixel shifted to (%g, %g, depth %g)", name, r, pt, rx, ry, rz, wantX, wantY, fz)
				}
				sx, _, _ := cam.WorldToScreen(pt, regionW, regionH)
				if !(math.Abs(float64(sx.X-rx)) <= 1e-3) || !(math.Abs(float64(sx.Y-ry)) <= 1e-3) {
					t.Errorf("%s region %+v point %v: WorldToScreen = %v, want region pixel (%g, %g)", name, r, pt, sx, rx, ry)
				}
			}
		}
	}
}

func TestProjectionRegionValidate(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	for _, tc := range []struct {
		r  scene3d.ProjectionRegion
		ok bool
	}{
		{scene3d.ProjectionRegion{}, true},
		{scene3d.FullRegion(), true},
		{scene3d.ProjectionRegion{MinX: 0.25, MinY: 0.1, MaxX: 0.5, MaxY: 0.9}, true},
		{scene3d.ProjectionRegion{MinX: nan, MaxX: 1, MaxY: 1}, false},
		{scene3d.ProjectionRegion{MaxX: inf, MaxY: 1}, false},
		{scene3d.ProjectionRegion{MinX: -0.1, MaxX: 1, MaxY: 1}, false},
		{scene3d.ProjectionRegion{MaxX: 1, MaxY: 1.1}, false},
		{scene3d.ProjectionRegion{MinX: 0.6, MaxX: 0.4, MaxY: 1}, false},
		{scene3d.ProjectionRegion{MinX: 0.5, MaxX: 0.5, MaxY: 1}, false},
		{scene3d.ProjectionRegion{MinY: 0.5, MaxX: 1, MaxY: 0.5}, false},
	} {
		if err := tc.r.Validate(); (err == nil) != tc.ok {
			t.Errorf("Validate(%+v) = %v, want ok=%v", tc.r, err, tc.ok)
		}
		if !tc.ok {
			p := scene3d.PerspectiveProjection(1, 1, 0.1, 10)
			want := p.Matrix()
			p.Region = tc.r
			if got := p.Matrix(); got != want {
				t.Errorf("Matrix with invalid region %+v = %v, want the full-frame matrix", tc.r, got)
			}
		}
	}
}

func TestProjectionLerpRegion(t *testing.T) {
	inner := scene3d.ProjectionRegion{MinX: 0.25, MinY: 0.25, MaxX: 0.75, MaxY: 0.75}
	a := scene3d.PerspectiveProjection(1, 1, 0.1, 10)
	b := a
	b.Region = inner
	if got, want := a.Lerp(b, 0.5).Region, (scene3d.ProjectionRegion{MinX: 0.125, MinY: 0.125, MaxX: 0.875, MaxY: 0.875}); got != want {
		t.Errorf("Lerp from no region halfway = %+v, want %+v (the zero region blends as the full frame)", got, want)
	}
	if got := b.Lerp(b, 0.3).Region; got != inner {
		t.Errorf("Lerp between equal regions = %+v, want %+v", got, inner)
	}
	full := a
	full.Region = scene3d.FullRegion()
	if got := a.Lerp(full, 0.5).Region; got != (scene3d.ProjectionRegion{}) {
		t.Errorf("Lerp between full-frame regions = %+v, want the zero region", got)
	}
}
