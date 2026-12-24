package camera_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/a11y"
	"github.com/nsgo-dev/nsgo-game/pkg/camera"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func approxEq32(a, b, eps float32) bool {
	return float32(math.Abs(float64(a-b))) <= eps
}

func approxVec3(a, b math3d.Vec3, eps float32) bool {
	return a.Sub(b).Len() <= eps
}

func TestDirectorPrioritiesSoloAndActive(t *testing.T) {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{}, math3d.DegToRad(60), 16.0/9.0, 0.1, 200)
	d := camera.NewDirector3D(cam)
	d.DefaultBlend = camera.BlendDef{} // Cut for pure arbitration test

	v1 := camera.NewFixed3D("base", math3d.Vec3{X: 1, Y: 2, Z: 3}, math3d.QuatIdentity())
	v2 := camera.NewFixed3D("aim", math3d.Vec3{X: 10, Y: 2, Z: 3}, math3d.QuatIdentity())
	v3 := camera.NewFixed3D("zone", math3d.Vec3{X: -5, Y: 4, Z: 8}, math3d.QuatIdentity())

	var transitions []string
	d.OnActiveChanged = func(prev, next *camera.VirtualCamera) {
		pn, nn := "", ""
		if prev != nil {
			pn = prev.Name
		}
		if next != nil {
			nn = next.Name
		}
		transitions = append(transitions, pn+"->"+nn)
	}

	d.Add(v1, 10)
	d.Add(v2, 5)
	d.Add(v3, 10) // Tie broken deterministically in Add order (v1 stays active).

	if got := d.Active(); got != v1 {
		t.Fatalf("Active() = %v, want %v (base)", got, v1)
	}
	d.Step(16 * time.Millisecond)
	if !approxVec3(cam.Pos, v1.Fixed3D.Pos, 1e-5) {
		t.Fatalf("cam.Pos = %v, want %v", cam.Pos, v1.Fixed3D.Pos)
	}

	// Raising v2 above v1 switches active camera.
	d.SetPriority(v2, 20)
	if got := d.Active(); got != v2 {
		t.Fatalf("Active() after SetPriority(v2, 20) = %v, want v2", got)
	}
	d.Step(16 * time.Millisecond)
	if !approxVec3(cam.Pos, v2.Fixed3D.Pos, 1e-5) {
		t.Fatalf("cam.Pos = %v, want %v", cam.Pos, v2.Fixed3D.Pos)
	}

	// Disabling v2 falls back to v1 (priority 10, added before v3).
	v2.SetEnabled(false)
	if got := d.Active(); got != v1 {
		t.Fatalf("Active() after disabling v2 = %v, want v1", got)
	}
	v2.SetEnabled(true)
	if got := d.Active(); got != v2 {
		t.Fatalf("Active() after re-enabling v2 = %v, want v2", got)
	}

	// Solo overrides even disabled/lower-priority cameras.
	v3.SetEnabled(false)
	d.Solo(v3)
	if got := d.Active(); got != v3 {
		t.Fatalf("Active() during Solo(v3) = %v, want v3", got)
	}
	d.Step(16 * time.Millisecond)
	if !approxVec3(cam.Pos, v3.Fixed3D.Pos, 1e-5) {
		t.Fatalf("cam.Pos during Solo = %v, want %v", cam.Pos, v3.Fixed3D.Pos)
	}

	// Clearing Solo restores highest-priority enabled camera (v2).
	d.Solo(nil)
	if got := d.Active(); got != v2 {
		t.Fatalf("Active() after Solo(nil) = %v, want v2", got)
	}

	if len(transitions) < 5 {
		t.Fatalf("expected transitions recorded, got %v", transitions)
	}
}

func TestDirectorBlendsPerPairOverridesAndCurve(t *testing.T) {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{}, math3d.DegToRad(60), 16.0/9.0, 0.1, 200)
	d := camera.NewDirector3D(cam)
	d.DefaultBlend = camera.BlendDef{Duration: 1 * time.Second, Style: camera.BlendLinear}

	a := camera.NewFixed3D("a", math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.QuatIdentity())
	b := camera.NewFixed3D("b", math3d.Vec3{X: 10, Y: 0, Z: 0}, math3d.QuatIdentity())
	c := camera.NewFixed3D("c", math3d.Vec3{X: 10, Y: 20, Z: 0}, math3d.QuatIdentity())

	// Custom resource.Curve: quadratic ease-in (t^2).
	curve := &resource.Curve{
		Header: resource.Header{Version: resource.CurrentVersion, Type: resource.KindCurve},
		Keys: []resource.Key{
			{Time: 0, Value: 0, Interp: resource.InterpQuadIn},
			{Time: 1, Value: 1},
		},
	}
	if err := curve.Validate(); err != nil {
		t.Fatalf("curve.Validate: %v", err)
	}

	d.SetBlendOverride(a, b, camera.BlendDef{Duration: 400 * time.Millisecond, Curve: curve})
	d.SetBlendOverrideByName("b", "c", camera.BlendDef{Style: camera.BlendCut})

	d.Add(a, 1)
	d.Add(b, 0)
	d.Add(c, 0)
	d.Snap()

	// Transition a -> b uses custom curve over 400ms.
	d.SetPriority(b, 10)
	if !d.Blending() {
		t.Fatal("expected Blending() == true after priority switch")
	}
	d.Step(200 * time.Millisecond) // progress 0.5 -> quad_in(0.5) = 0.25 -> X = 2.5
	if !approxEq32(cam.Pos.X, 2.5, 1e-4) {
		t.Fatalf("a->b mid-curve X = %v, want 2.5", cam.Pos.X)
	}
	d.Step(200 * time.Millisecond) // complete -> X = 10
	if d.Blending() {
		t.Fatal("expected Blending() == false after blend duration elapsed")
	}
	if !approxEq32(cam.Pos.X, 10, 1e-4) {
		t.Fatalf("a->b end X = %v, want 10", cam.Pos.X)
	}

	// Transition b -> c uses cut override by name.
	d.SetPriority(c, 20)
	if d.Blending() {
		t.Fatal("expected cut override b->c to not enter Blending()")
	}
	d.Step(10 * time.Millisecond)
	if !approxVec3(cam.Pos, c.Fixed3D.Pos, 1e-4) {
		t.Fatalf("b->c cut Pos = %v, want %v", cam.Pos, c.Fixed3D.Pos)
	}
}

func TestDirectorBlendInterruptedMidBlendStartsFromCurrentPose(t *testing.T) {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{}, math3d.DegToRad(60), 16.0/9.0, 0.1, 200)
	d := camera.NewDirector3D(cam)
	d.DefaultBlend = camera.BlendDef{Duration: 1 * time.Second, Style: camera.BlendLinear}

	a := camera.NewFixed3D("a", math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.QuatIdentity())
	b := camera.NewFixed3D("b", math3d.Vec3{X: 10, Y: 0, Z: 0}, math3d.QuatIdentity())
	c := camera.NewFixed3D("c", math3d.Vec3{X: 4, Y: 10, Z: 0}, math3d.QuatIdentity())

	d.Add(a, 1)
	d.Add(b, 0)
	d.Add(c, 0)
	d.Snap()

	// Start blending a -> b over 1s.
	d.SetPriority(b, 5)
	d.Step(400 * time.Millisecond) // X should be exactly 4.0
	midPose := cam.Pos
	if !approxEq32(midPose.X, 4.0, 1e-4) {
		t.Fatalf("mid-blend X = %v, want 4.0", midPose.X)
	}

	// Interrupt mid-blend by activating c! The new blend must start from (4, 0, 0), not a or b.
	d.SetPriority(c, 10)
	// Step 0ms -> starts right at midPose (4, 0, 0).
	d.Step(0)
	if !approxVec3(cam.Pos, midPose, 1e-4) {
		t.Fatalf("interrupted blend start Pos = %v, want %v (no pop)", cam.Pos, midPose)
	}
	// Step 500ms -> halfway between (4, 0, 0) and (4, 10, 0) => (4, 5, 0).
	d.Step(500 * time.Millisecond)
	if !approxVec3(cam.Pos, math3d.Vec3{X: 4, Y: 5, Z: 0}, 1e-4) {
		t.Fatalf("interrupted blend halfway Pos = %v, want (4, 5, 0)", cam.Pos)
	}
	// Step 500ms -> finishes at c (4, 10, 0).
	d.Step(500 * time.Millisecond)
	if d.Blending() || !approxVec3(cam.Pos, c.Fixed3D.Pos, 1e-4) {
		t.Fatalf("interrupted blend end Pos = %v Blending=%v, want %v false", cam.Pos, d.Blending(), c.Fixed3D.Pos)
	}
}

func TestDirector2DBlenAndInterruptedBlend(t *testing.T) {
	cam := &tilemap.Camera{Width: 320, Height: 180, Zoom: 1}
	d := camera.NewDirector2D(cam)
	d.DefaultBlend = camera.BlendDef{Duration: 1 * time.Second, Style: camera.BlendLinear}

	a := camera.NewFixed2D("a", 0, 0, 1)
	b := camera.NewFixed2D("b", 100, 0, 2)
	c := camera.NewFixed2D("c", 50, 100, 1)

	d.Add(a, 1)
	d.Add(b, 0)
	d.Add(c, 0)
	d.Snap()

	d.SetPriority(b, 5)
	d.Step(500 * time.Millisecond) // X=50, Y=0, Zoom=1.5
	if !approxEq32(cam.X, 50, 1e-3) || !approxEq32(cam.Zoom, 1.5, 1e-3) {
		t.Fatalf("2D mid-blend got (%v, %v) zoom=%v, want (50, 0) zoom=1.5", cam.X, cam.Y, cam.Zoom)
	}

	// Interrupt to c: starts at (50, 0, zoom 1.5) and halfway to (50, 100, zoom 1) is (50, 50, zoom 1.25).
	d.SetPriority(c, 10)
	d.Step(500 * time.Millisecond)
	if !approxEq32(cam.X, 50, 1e-3) || !approxEq32(cam.Y, 50, 1e-3) || !approxEq32(cam.Zoom, 1.25, 1e-3) {
		t.Fatalf("2D interrupted mid-blend got (%v, %v) zoom=%v, want (50, 50) zoom=1.25", cam.X, cam.Y, cam.Zoom)
	}
	d.Step(500 * time.Millisecond)
	if !approxEq32(cam.X, 50, 1e-3) || !approxEq32(cam.Y, 100, 1e-3) || !approxEq32(cam.Zoom, 1, 1e-3) {
		t.Fatalf("2D final got (%v, %v) zoom=%v, want (50, 100) zoom=1", cam.X, cam.Y, cam.Zoom)
	}
}

func TestDirectorReduceMotionFromAssistAndScope(t *testing.T) {
	var assist *a11y.Assist
	var scope *core.Scope
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		scope = cx
		assist = a11y.NewAssistFromSettings(cx, nil)
		return core.View{}
	}, nsgotest.Environment(core.Environment{ReduceMotion: true}))

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{}, math3d.DegToRad(60), 16.0/9.0, 0.1, 200)
	d := camera.NewDirector3D(cam)
	d.Assist = assist
	d.Scope = scope
	d.Add(camera.NewFixed3D("base", math3d.Vec3{}, math3d.QuatIdentity()), 1)
	d.Snap()

	src := &camera.ImpulseSource{
		Seed: 42,
		Profile: camera.ImpulseProfile{
			PositionAmplitude: math3d.Vec3{X: 2, Y: 2, Z: 2},
			RotationAmplitude: math3d.Vec3{X: 0.2, Y: 0.2, Z: 0.2},
			Frequency:         18,
			Decay:             1,
		},
	}

	d.Impulse(src, 1.0)
	d.Step(16 * time.Millisecond)
	if d.ImpulseOffset3D() != (math3d.Vec3{}) || d.ImpulseRotation3D() != (math3d.Vec3{}) {
		t.Fatalf("expected zero impulse offset under ReduceMotion=true, got pos=%v rot=%v", d.ImpulseOffset3D(), d.ImpulseRotation3D())
	}

	// Disable reduced motion via Assist and verify impulse shake becomes active.
	app.Post(func() { _ = assist.SetReduceMotion(false) })
	app.Settle()
	d.Step(16 * time.Millisecond)
	if d.ImpulseOffset3D().Len() == 0 {
		t.Fatal("expected non-zero impulse offset after SetReduceMotion(false)")
	}
}

func TestDirectorSteadyStateZeroAllocations(t *testing.T) {
	cam3 := scene3d.NewPerspectiveCamera(math3d.Vec3{}, math3d.DegToRad(60), 16.0/9.0, 0.1, 200)
	d3 := camera.NewDirector3D(cam3)
	tp := scene3d.NewThirdPersonController()
	v3 := camera.NewThirdPerson3D("tp", tp)
	pos, fwd := math3d.Vec3{X: 1, Z: -2}, math3d.Vec3Forward()
	v3.ThirdTargetFunc = func() (math3d.Vec3, math3d.Vec3) { return pos, fwd }
	d3.Add(v3, 10)
	d3.Confiner3D = camera.NewBoxConfiner3D(math3d.AABB{Min: math3d.Vec3{X: -20, Y: -5, Z: -20}, Max: math3d.Vec3{X: 20, Y: 20, Z: 20}})
	d3.Snap()
	src := &camera.ImpulseSource{Seed: 1, Profile: camera.DefaultImpulseProfile()}
	d3.Impulse(src, 0.5)
	d3.Step(16 * time.Millisecond)

	allocs := testing.AllocsPerRun(20, func() {
		d3.Step(16 * time.Millisecond)
	})
	if !(allocs <= 0) {
		t.Fatalf("Director3D.Step steady-state allocations = %v, want 0", allocs)
	}
}
