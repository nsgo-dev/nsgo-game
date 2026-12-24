package camera_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/camera"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo-game/pkg/tween"
	"github.com/nsgo-dev/nsgo/core"
)

func isFiniteVec3Test(v math3d.Vec3) bool {
	return !math.IsNaN(float64(v.X)) && !math.IsInf(float64(v.X), 0) &&
		!math.IsNaN(float64(v.Y)) && !math.IsInf(float64(v.Y), 0) &&
		!math.IsNaN(float64(v.Z)) && !math.IsInf(float64(v.Z), 0)
}

func isFiniteQuatTest(q math3d.Quat) bool {
	return !math.IsNaN(float64(q.X)) && !math.IsInf(float64(q.X), 0) &&
		!math.IsNaN(float64(q.Y)) && !math.IsInf(float64(q.Y), 0) &&
		!math.IsNaN(float64(q.Z)) && !math.IsInf(float64(q.Z), 0) &&
		!math.IsNaN(float64(q.W)) && !math.IsInf(float64(q.W), 0)
}

func TestDirectorEmptyNilTargetsAndZeroDurationBlends(t *testing.T) {
	// Empty 3D director (with and without Camera3D, with impulse).
	var zeroDir camera.Director
	zeroDir.Step(16 * time.Millisecond)
	zeroDir.Snap()
	if zeroDir.Active() != nil || zeroDir.NextActive(nil) != nil {
		t.Fatal("zero Director should have nil Active/NextActive")
	}

	cam3 := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 1, Y: 2, Z: 3}, math3d.DegToRad(60), 16.0/9.0, 0.1, 200)
	d3 := camera.NewDirector3D(cam3)
	d3.Impulse(&camera.ImpulseSource{Seed: 3}, 0.5)
	d3.Step(16 * time.Millisecond)
	if !isFiniteVec3Test(cam3.Pos) || cam3.Pos == (math3d.Vec3{X: 1, Y: 2, Z: 3}) {
		t.Fatalf("empty Director3D should apply impulse around initial Camera3D pos, got %v", cam3.Pos)
	}
	for range 40 {
		d3.Step(50 * time.Millisecond)
	}
	if !approxVec3(cam3.Pos, math3d.Vec3{X: 1, Y: 2, Z: 3}, 1e-4) {
		t.Fatalf("empty Director3D should settle back to initial pos after impulse decay, got %v", cam3.Pos)
	}

	// Empty 2D director.
	cam2 := &tilemap.Camera{X: 10, Y: 20, Zoom: 1.5, Width: 320, Height: 180}
	d2 := camera.NewDirector2D(cam2)
	d2.Step(16 * time.Millisecond)
	if !approxEq32(cam2.X, 10, 1e-4) || !approxEq32(cam2.Y, 20, 1e-4) {
		t.Fatalf("empty Director2D moved camera unexpectedly to (%v, %v)", cam2.X, cam2.Y)
	}

	// Zero/negative duration and BlendCut transitions must cut immediately without entering Blending().
	a := camera.NewFixed3D("a", math3d.Vec3{X: 0}, math3d.QuatIdentity())
	b := camera.NewFixed3D("b", math3d.Vec3{X: 5}, math3d.QuatIdentity())
	c := camera.NewFixed3D("c", math3d.Vec3{X: 9}, math3d.QuatIdentity())
	d3.Add(a, 1)
	d3.Add(b, 0)
	d3.Add(c, 0)
	d3.Snap()

	d3.SetBlendOverride(a, b, camera.BlendDef{Duration: -50 * time.Millisecond, Style: camera.BlendLinear})
	d3.SetBlendOverrideByName("b", "c", camera.BlendDef{Duration: 500 * time.Millisecond, Style: camera.BlendCut})
	d3.SetPriority(b, 5)
	if d3.Blending() {
		t.Fatal("negative-duration blend should cut immediately")
	}
	d3.Step(0)
	if !approxVec3(cam3.Pos, b.Fixed3D.Pos, 1e-4) {
		t.Fatalf("negative-duration cut Pos = %v, want %v", cam3.Pos, b.Fixed3D.Pos)
	}

	d3.SetPriority(c, 10)
	if d3.Blending() {
		t.Fatal("BlendCut with positive duration should cut immediately")
	}
	d3.Step(0)
	if !approxVec3(cam3.Pos, c.Fixed3D.Pos, 1e-4) {
		t.Fatalf("BlendCut Pos = %v, want %v", cam3.Pos, c.Fixed3D.Pos)
	}

	// Override precedence: exact pointer > exact name > pointer wildcard > name wildcard > full wildcard.
	d3.ClearBlendOverrides()
	d3.SetBlendOverride(nil, nil, camera.BlendDef{Duration: 100 * time.Millisecond, Style: camera.BlendLinear})
	d3.SetBlendOverrideByName("", "a", camera.BlendDef{Duration: 200 * time.Millisecond, Style: camera.BlendLinear})
	d3.SetBlendOverride(nil, a, camera.BlendDef{Duration: 300 * time.Millisecond, Style: camera.BlendLinear})
	d3.SetBlendOverrideByName("c", "a", camera.BlendDef{Duration: 400 * time.Millisecond, Style: camera.BlendLinear})
	d3.SetPriority(a, 20) // c -> a should pick exact name (400ms) over pointer wildcard (300ms)
	if !d3.Blending() {
		t.Fatal("expected blend c->a")
	}
	d3.Step(200 * time.Millisecond) // 0.5 of 400ms => X = 4.5
	if !approxEq32(cam3.Pos.X, 4.5, 1e-3) {
		t.Fatalf("exact name override should beat pointer wildcard: got X=%v, want 4.5", cam3.Pos.X)
	}

	// Nil targets & nil VirtualCamera receiver must never panic.
	var nilVC *camera.VirtualCamera
	_ = nilVC.Enabled()
	nilVC.SetEnabled(true)
	_ = nilVC.Pose3D()
	_ = nilVC.Pose2D()
	nilVC.SetTarget3D(math3d.Vec3{}, math3d.Vec3Forward())
	nilVC.SetTarget2D(core.Point{}, core.Point{}, 0, 0)
	nilVC.SetDollyProgress(0.5)
	_ = nilVC.DollyProgress()
	nilVC.Snap()

	for _, vc := range []*camera.VirtualCamera{
		camera.NewOrbit3D("o", nil),
		camera.NewFPS3D("f", nil),
		camera.NewThirdPerson3D("tp", nil),
		camera.NewDolly3D("d3", nil),
		camera.NewGroup3D("g3"),
	} {
		d3.Add(vc, 100)
		d3.Step(16 * time.Millisecond)
		if !isFiniteVec3Test(cam3.Pos) || !isFiniteQuatTest(cam3.Rot) {
			t.Fatalf("non-finite pose from nil-target %s: pos=%v rot=%v", vc.Name, cam3.Pos, cam3.Rot)
		}
		d3.Remove(vc)
	}
	for _, vc := range []*camera.VirtualCamera{
		camera.NewRig2D("r2", nil),
		camera.NewDolly2D("d2", nil),
		camera.NewGroup2D("g2"),
	} {
		d2.Add(vc, 100)
		d2.Step(16 * time.Millisecond)
		p := d2.Pose2D()
		if math.IsNaN(float64(p.X)) || math.IsNaN(float64(p.Y)) || math.IsNaN(float64(p.Zoom)) {
			t.Fatalf("non-finite 2D pose from nil-target %s: %+v", vc.Name, p)
		}
		d2.Remove(vc)
	}
}

func TestNaNInfAndHugePingPongSafety(t *testing.T) {
	nan32 := float32(math.NaN())
	inf32 := float32(math.Inf(1))

	cam3 := scene3d.NewPerspectiveCamera(math3d.Vec3{}, math3d.DegToRad(60), 16.0/9.0, 0.1, 200)
	d3 := camera.NewDirector3D(cam3)

	// Group3D with NaN/Inf weights & NaN target position must ignore bad entries and remain finite.
	vg3 := camera.NewGroup3D("g3",
		camera.GroupTarget3D{Pos: math3d.Vec3{X: 2, Y: 0, Z: 0}, Weight: 1},
		camera.GroupTarget3D{Pos: math3d.Vec3{X: 100, Y: 0, Z: 0}, Weight: nan32},
		camera.GroupTarget3D{Pos: math3d.Vec3{X: 100, Y: 0, Z: 0}, Weight: inf32},
		camera.GroupTarget3D{Pos: math3d.Vec3{X: nan32, Y: 0, Z: 0}, Weight: 1},
	)
	vg3.Group3D.PositionSmoothing = nan32
	vg3.Group3D.ZoomSmoothing = nan32
	d3.Add(vg3, 10)
	d3.Step(16 * time.Millisecond)
	if !isFiniteVec3Test(cam3.Pos) || !isFiniteQuatTest(cam3.Rot) || !approxEq32(cam3.Pos.X, 2, 1e-4) {
		t.Fatalf("Group3D NaN safety failed: pos=%v rot=%v", cam3.Pos, cam3.Rot)
	}

	// Dolly3D ping-pong with huge delta must finish instantaneously in O(1) without hanging.
	path3 := camera.NewPath3D([]camera.PathPoint3D{
		{Pos: math3d.Vec3{X: 0}, Out: math3d.Vec3{X: 3}},
		{Pos: math3d.Vec3{X: 10}, In: math3d.Vec3{X: -3}},
	}, false)
	vd3 := camera.NewDolly3D("dolly_huge", path3)
	vd3.Dolly3D.Loop = true
	vd3.Dolly3D.PingPong = true
	vd3.Dolly3D.Speed = 1e8
	d3.Add(vd3, 20)
	d3.Step(10 * time.Second)
	if !isFiniteVec3Test(cam3.Pos) || !(cam3.Pos.X >= -0.01) || !(cam3.Pos.X <= 10.01) {
		t.Fatalf("Dolly3D huge ping-pong produced out-of-range/non-finite Pos: %v", cam3.Pos)
	}
	vd3.SetDollyProgress(nan32)
	d3.Step(16 * time.Millisecond)
	if !isFiniteVec3Test(cam3.Pos) {
		t.Fatalf("Dolly3D SetDollyProgress(NaN) produced non-finite Pos: %v", cam3.Pos)
	}
	_ = camera.ClosestT3D(path3, math3d.Vec3{X: nan32})

	// Confiner3D with NaN smoothing, NaN HalfExtents, and NaN Step input.
	oc := camera.NewOrientedBoxConfiner3D(math3d.Vec3{}, math3d.Quat{}, math3d.Vec3{X: nan32, Y: 5, Z: 5})
	oc.Smoothing = nan32
	oc.Padding = nan32
	p := oc.Step(math3d.Vec3{X: 2, Y: 1, Z: 1}, 16*time.Millisecond)
	if !isFiniteVec3Test(p) {
		t.Fatalf("Confiner3D NaN HalfExtents/Smoothing produced %v", p)
	}
	p2 := oc.Step(math3d.Vec3{X: nan32, Y: 0, Z: 0}, 16*time.Millisecond)
	if !isFiniteVec3Test(p2) {
		t.Fatalf("Confiner3D NaN input produced %v", p2)
	}

	// Non-finite Impulse strength is ignored.
	d3.Impulse(nil, nan32)
	d3.Impulse(nil, inf32)
	d3.Impulse(nil, -1)
	if d3.ActiveImpulses() != 0 {
		t.Fatalf("expected 0 impulses from invalid strengths, got %d", d3.ActiveImpulses())
	}

	// 2D NaN safety for Group2D and Dolly2D.
	cam2 := &tilemap.Camera{Width: 320, Height: 180, Zoom: 1}
	d2 := camera.NewDirector2D(cam2)
	vg2 := camera.NewGroup2D("g2",
		camera.GroupTarget2D{Pos: core.Point{X: 40, Y: 60}, Weight: 1},
		camera.GroupTarget2D{Pos: core.Point{X: 500, Y: 60}, Weight: nan32},
		camera.GroupTarget2D{Pos: core.Point{X: core.Points(nan32), Y: 0}, Weight: 1},
	)
	vg2.Group2D.MinZoom = nan32
	vg2.Group2D.MaxZoom = nan32
	d2.Add(vg2, 10)
	d2.Step(16 * time.Millisecond)
	if !approxEq32(cam2.X, 40, 1e-3) || !approxEq32(cam2.Y, 60, 1e-3) {
		t.Fatalf("Group2D NaN safety failed: (%v, %v)", cam2.X, cam2.Y)
	}

	bp := tween.NewBezierPath([]tween.BezierPoint{
		{Pos: core.Point{X: 0, Y: 0}, Out: core.Point{X: 20, Y: 0}},
		{Pos: core.Point{X: 100, Y: 0}, In: core.Point{X: -20, Y: 0}},
	}, false)
	vd2 := camera.NewDolly2D("d2", bp)
	vd2.Dolly2D.Loop = true
	vd2.Dolly2D.PingPong = true
	vd2.Dolly2D.Speed = 1e8
	d2.Add(vd2, 20)
	d2.Step(10 * time.Second)
	if math.IsNaN(float64(cam2.X)) || !(cam2.X >= -0.1) || !(cam2.X <= 100.1) {
		t.Fatalf("Dolly2D huge ping-pong produced out-of-range/NaN X: %v", cam2.X)
	}
}
