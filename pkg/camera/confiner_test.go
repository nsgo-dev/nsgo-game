package camera_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/camera"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func TestConfiner3DBoxAndSmoothing(t *testing.T) {
	box := math3d.AABB{
		Min: math3d.Vec3{X: -5, Y: 0, Z: -5},
		Max: math3d.Vec3{X: 5, Y: 10, Z: 5},
	}
	c := camera.NewBoxConfiner3D(box)
	c.Padding = 1

	// Clamps immediately when Smoothing == 0.
	out := c.Clamp(math3d.Vec3{X: 12, Y: -3, Z: 8})
	want := math3d.Vec3{X: 4, Y: 1, Z: 4}
	if !approxVec3(out, want, 1e-4) {
		t.Fatalf("Clamp = %v, want %v", out, want)
	}
	if !c.Contains(out) {
		t.Fatalf("Contains(%v) = false, want true", out)
	}

	// With Smoothing > 0: zero lag when inside -> inside, smooth convergence when outside -> inside.
	c.Smoothing = 10
	c.Reset()
	p0 := c.Step(math3d.Vec3{X: 0, Y: 5, Z: 0}, 16*time.Millisecond)
	if !approxVec3(p0, math3d.Vec3{X: 0, Y: 5, Z: 0}, 1e-5) {
		t.Fatalf("first inside step = %v", p0)
	}
	p1 := c.Step(math3d.Vec3{X: 2, Y: 5, Z: 0}, 16*time.Millisecond)
	if !approxVec3(p1, math3d.Vec3{X: 2, Y: 5, Z: 0}, 1e-5) {
		t.Fatalf("inside->inside should have zero lag, got %v", p1)
	}
	// Moving outside should stay inside and approach wall (4, 5, 0) smoothly over steps.
	p2 := c.Step(math3d.Vec3{X: 10, Y: 5, Z: 0}, 16*time.Millisecond)
	if !(p2.X > 2) || !(p2.X < 4) {
		t.Fatalf("smoothed outside step X = %v, want strictly in (2, 4)", p2.X)
	}
	for range 120 {
		p2 = c.Step(math3d.Vec3{X: 10, Y: 5, Z: 0}, 16*time.Millisecond)
	}
	if !approxVec3(p2, math3d.Vec3{X: 4, Y: 5, Z: 0}, 1e-3) {
		t.Fatalf("smoothed convergence X = %v, want (4, 5, 0)", p2)
	}
}

func TestConfiner3DOrientedBoxAndConvexHull(t *testing.T) {
	rot := math3d.QuatFromAxisAngle(math3d.Vec3Up(), math3d.DegToRad(45))
	oc := camera.NewOrientedBoxConfiner3D(math3d.Vec3{X: 10, Y: 0, Z: 0}, rot, math3d.Vec3{X: 2, Y: 2, Z: 2})
	in := oc.Clamp(math3d.Vec3{X: 20, Y: 0, Z: 0})
	if !oc.Contains(in) {
		t.Fatalf("oriented box clamped point %v not contained", in)
	}

	// Build a wedge / pyramid convex hull from 5 points.
	pts := []math3d.Vec3{
		{X: -4, Y: 0, Z: -4},
		{X: 4, Y: 0, Z: -4},
		{X: 4, Y: 0, Z: 4},
		{X: -4, Y: 0, Z: 4},
		{X: 0, Y: 6, Z: 0},
	}
	hc, err := camera.NewConvexHullConfiner3D(pts)
	if err != nil {
		t.Fatalf("NewConvexHullConfiner3D: %v", err)
	}
	if !hc.Contains(math3d.Vec3{X: 0, Y: 2, Z: 0}) {
		t.Fatal("interior point (0, 2, 0) should be inside pyramid")
	}
	if hc.Contains(math3d.Vec3{X: 3, Y: 5, Z: 0}) {
		t.Fatal("exterior point (3, 5, 0) should be outside pyramid")
	}
	clamped := hc.Clamp(math3d.Vec3{X: 3, Y: 5, Z: 0})
	if !hc.Contains(clamped) {
		t.Fatalf("clamped pyramid point %v not contained", clamped)
	}

	// Coplanar points must fail with ErrDegenerateConfiner.
	if _, err := camera.NewConvexHullConfiner3D([]math3d.Vec3{{X: 0}, {X: 1}, {Z: 1}, {X: 2, Z: 2}}); err == nil {
		t.Fatal("expected error for coplanar convex hull")
	}
}
