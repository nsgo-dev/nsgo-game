package scene3d_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

func TestFOVYFromFocalLength(t *testing.T) {
	for _, fit := range []scene3d.SensorFit{scene3d.SensorFitAuto, ""} {
		got := math3d.RadToDeg(scene3d.FOVYFromFocalLength(50, 36, 24, fit, 16.0/9.0))
		if !(math.Abs(float64(got-22.895)) <= 0.01) {
			t.Fatalf("fit=%q 16:9 FOVY = %v, want about 22.895", fit, got)
		}
		got = math3d.RadToDeg(scene3d.FOVYFromFocalLength(50, 36, 24, fit, 9.0/16.0))
		if !(math.Abs(float64(got-39.598)) <= 0.01) {
			t.Fatalf("fit=%q 9:16 FOVY = %v, want about 39.598", fit, got)
		}
	}

	const f, sw, sh, aspect = 35.0, 36.0, 24.0, 2.0
	fovX := 2 * math.Atan(sw/(2*f))
	wantH := 2 * math.Atan(math.Tan(fovX/2)/aspect)
	if got := scene3d.FOVYFromFocalLength(f, sw, sh, scene3d.SensorFitHorizontal, aspect); !(math.Abs(float64(got)-wantH) <= 1e-5) {
		t.Fatalf("horizontal fit = %v, want %v", got, wantH)
	}
	wantV := 2 * math.Atan(sh/(2*f))
	if got := scene3d.FOVYFromFocalLength(f, sw, sh, scene3d.SensorFitVertical, aspect); !(math.Abs(float64(got)-wantV) <= 1e-5) {
		t.Fatalf("vertical fit = %v, want %v", got, wantV)
	}

	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	ninf := float32(math.Inf(-1))
	wantFallback := math3d.DegToRad(60)
	for _, tc := range []struct {
		name           string
		focal, w, h, a float32
	}{
		{"zero_focal", 0, 36, 24, 16.0 / 9},
		{"neg_focal", -50, 36, 24, 16.0 / 9},
		{"nan_focal", nan, 36, 24, 16.0 / 9},
		{"inf_focal", inf, 36, 24, 16.0 / 9},
		{"zero_sw", 50, 0, 24, 16.0 / 9},
		{"nan_sw", 50, nan, 24, 16.0 / 9},
		{"inf_sw", 50, inf, 24, 16.0 / 9},
		{"zero_sh", 50, 36, 0, 16.0 / 9},
		{"ninf_sh", 50, 36, ninf, 16.0 / 9},
	} {
		if got := scene3d.FOVYFromFocalLength(tc.focal, tc.w, tc.h, scene3d.SensorFitAuto, tc.a); got != wantFallback {
			t.Fatalf("%s: FOVY = %v, want fallback %v", tc.name, got, wantFallback)
		}
	}
	wantSquare := scene3d.FOVYFromFocalLength(50, 36, 24, scene3d.SensorFitAuto, 1)
	for _, badAspect := range []float32{0, -1, nan, inf, ninf} {
		if got := scene3d.FOVYFromFocalLength(50, 36, 24, scene3d.SensorFitAuto, badAspect); got != wantSquare {
			t.Fatalf("bad aspect %v: FOVY = %v, want aspect=1 value %v", badAspect, got, wantSquare)
		}
	}
}

func TestCameraEye(t *testing.T) {
	persp := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 1, Y: 2, Z: 3}, math3d.DegToRad(60), 1, 0.1, 100)
	if e := persp.Eye(); e != (math3d.Vec4{X: 1, Y: 2, Z: 3, W: 1}) {
		t.Fatalf("perspective Eye = %v, want (1, 2, 3, 1)", e)
	}

	ortho := scene3d.NewOrthographicCamera(math3d.Vec3{X: 4, Y: 4}, 10, 1, 0.1, 100)
	ortho.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	e := ortho.Eye()
	if e.W != 0 {
		t.Fatalf("orthographic Eye.W = %v, want 0", e.W)
	}
	// The direction toward the viewer is the same from every world point.
	want := ortho.Forward().Neg()
	if !(math3d.Vec3{X: e.X, Y: e.Y, Z: e.Z}).ApproxEqual(want, eps) {
		t.Fatalf("orthographic Eye = %v, want (%v, 0)", e, want)
	}
}

func TestCameraSetViewport(t *testing.T) {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(60), 1, 0.1, 100)
	cam.SetViewport(1920, 1080)
	if !math3d.ApproxEqual(cam.Projection.Aspect, 16.0/9.0, eps) {
		t.Fatalf("Aspect = %v, want 16/9", cam.Projection.Aspect)
	}
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	for _, size := range [][2]float32{{0, 10}, {10, 0}, {-1, 5}, {nan, 10}, {10, nan}, {0, 0}, {inf, 10}, {10, inf}, {-inf, -1}} {
		cam.SetViewport(size[0], size[1])
		if !math3d.ApproxEqual(cam.Projection.Aspect, 16.0/9.0, eps) {
			t.Fatalf("SetViewport(%v, %v) changed Aspect to %v", size[0], size[1], cam.Projection.Aspect)
		}
	}
}

func TestCameraLerp(t *testing.T) {
	a := scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(40), 1, 0.1, 100)
	b := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 10}, math3d.DegToRad(80), 2, 0.5, 200)
	b.Rot = math3d.QuatFromAxisAngle(math3d.Vec3Up(), math3d.DegToRad(90))

	if got := a.Lerp(b, 0); !got.Pos.ApproxEqual(a.Pos, eps) || !got.Rot.ApproxEqual(a.Rot, eps) || got.Projection != a.Projection {
		t.Fatalf("Lerp(0) = %+v, want a", got)
	}
	if got := a.Lerp(b, 1); !got.Pos.ApproxEqual(b.Pos, eps) || !got.Rot.ApproxEqual(b.Rot, eps) || !projApprox(got.Projection, b.Projection) {
		t.Fatalf("Lerp(1) = %+v, want b", got)
	}
	mid := a.Lerp(b, 0.5)
	if !mid.Pos.ApproxEqual(math3d.Vec3{X: 5}, eps) {
		t.Fatalf("Lerp(0.5).Pos = %v, want (5, 0, 0)", mid.Pos)
	}
	if want := math3d.QuatFromAxisAngle(math3d.Vec3Up(), math3d.DegToRad(45)); !mid.Rot.ApproxEqual(want, eps) {
		t.Fatalf("Lerp(0.5).Rot = %v, want 45 degrees about +Y", mid.Rot)
	}
	p := mid.Projection
	if !math3d.ApproxEqual(p.FOVY, math3d.DegToRad(60), eps) || !math3d.ApproxEqual(p.Aspect, 1.5, eps) ||
		!math3d.ApproxEqual(p.Near, 0.3, eps) || !math3d.ApproxEqual(p.Far, 150, eps) {
		t.Fatalf("Lerp(0.5).Projection = %+v", p)
	}

	// Projections of different kinds do not blend: the first holds until t reaches 1.
	o := scene3d.NewOrthographicCamera(math3d.Vec3Zero(), 10, 1, 0.1, 100)
	if got := a.Lerp(o, 0.99).Projection; got != a.Projection {
		t.Fatalf("mixed-kind Lerp(0.99).Projection = %+v, want a's", got)
	}
	if got := a.Lerp(o, 1).Projection; got != o.Projection {
		t.Fatalf("mixed-kind Lerp(1).Projection = %+v, want o's", got)
	}
}

func TestCameraLerpOrthographic(t *testing.T) {
	a := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 4, 1, 0.1, 50)
	b := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 10, 1, 0.1, 50)
	mid := a.Lerp(b, 0.5)
	if mid.Projection.Kind != scene3d.ProjectionOrthographic || !math3d.ApproxEqual(mid.Projection.OrthoHeight, 7, eps) {
		t.Fatalf("Lerp(0.5).Projection = %+v, want orthographic with OrthoHeight 7", mid.Projection)
	}
	if e := mid.Eye(); e.W != 0 {
		t.Fatalf("Lerp(0.5).Eye().W = %v, want 0", e.W)
	}
}

// TestProjectionLerpFromDefaults blends a projection that leaves fields at zero from the values Matrix uses for them, so the drawn view moves smoothly instead of jumping at t just above 0.
func TestProjectionLerpFromDefaults(t *testing.T) {
	zeroOrtho := scene3d.Projection{Kind: scene3d.ProjectionOrthographic}
	full := scene3d.OrthographicProjection(10, 2, 0.1, 50)
	if got := zeroOrtho.Lerp(full, 0); got.Matrix() != zeroOrtho.Matrix() {
		t.Fatalf("Lerp(0).Matrix() = %v, want %v", got.Matrix(), zeroOrtho.Matrix())
	}
	got := zeroOrtho.Lerp(full, 0.1)
	if want := math3d.Lerp(1000, 50, 0.1); !math3d.ApproxEqual(got.Far, want, 1e-3) {
		t.Fatalf("ortho Lerp(0.1).Far = %v, want %v", got.Far, want)
	}
	if want := math3d.Lerp(2, 10, 0.1); !math3d.ApproxEqual(got.OrthoHeight, want, eps) {
		t.Fatalf("ortho Lerp(0.1).OrthoHeight = %v, want %v", got.OrthoHeight, want)
	}
	if want := math3d.Lerp(1, 2, 0.1); !math3d.ApproxEqual(got.Aspect, want, eps) {
		t.Fatalf("ortho Lerp(0.1).Aspect = %v, want %v", got.Aspect, want)
	}

	zeroPersp := scene3d.Projection{}
	persp := scene3d.PerspectiveProjection(math3d.DegToRad(80), 1, 0.5, 200)
	got = zeroPersp.Lerp(persp, 0.5)
	if want := math3d.DegToRad(70); !math3d.ApproxEqual(got.FOVY, want, eps) {
		t.Fatalf("perspective Lerp(0.5).FOVY = %v, want %v", got.FOVY, want)
	}
	if !math3d.ApproxEqual(got.Near, 0.3, eps) || !math3d.ApproxEqual(got.Far, math3d.Lerp(1000.1, 200, 0.5), 1e-2) {
		t.Fatalf("perspective Lerp(0.5) near/far = %v/%v", got.Near, got.Far)
	}
}

func projApprox(a, b scene3d.Projection) bool {
	return a.Kind == b.Kind && math3d.ApproxEqual(a.FOVY, b.FOVY, eps) && math3d.ApproxEqual(a.OrthoHeight, b.OrthoHeight, eps) &&
		math3d.ApproxEqual(a.Aspect, b.Aspect, eps) && math3d.ApproxEqual(a.Near, b.Near, eps) && math3d.ApproxEqual(a.Far, b.Far, eps)
}

// TestCameraInterpolatedOnGameLoop keeps the camera from the previous update and draws prev.Lerp(cam, alpha), so every drawn position lies on the path between the last two fixed-step poses and the drawn camera never runs ahead of the simulation.
func TestCameraInterpolatedOnGameLoop(t *testing.T) {
	cam := scene3d.NewOrthographicCamera(math3d.Vec3Zero(), 10, 1, 0.1, 100)
	prev := *cam
	const speed = 6 // world units a second along +X
	var (
		draws   int
		lastX   float32
		updates int
	)
	loop := &gameloop.Loop{
		Rate: 30,
		Update: func(dt time.Duration) {
			prev = *cam
			cam.Pos.X += speed * float32(dt.Seconds())
			updates++
		},
		Draw: func(alpha float64) {
			drawn := prev.Lerp(cam, float32(alpha))
			if !(drawn.Pos.X >= prev.Pos.X-eps) || !(drawn.Pos.X <= cam.Pos.X+eps) {
				t.Errorf("drawn X %v outside [%v, %v]", drawn.Pos.X, prev.Pos.X, cam.Pos.X)
			}
			if !(drawn.Pos.X >= lastX-eps) {
				t.Errorf("drawn X went back from %v to %v", lastX, drawn.Pos.X)
			}
			want := math3d.Lerp(prev.Pos.X, cam.Pos.X, float32(alpha))
			if !math3d.ApproxEqual(drawn.Pos.X, want, eps) {
				t.Errorf("drawn X %v, want %v at alpha %v", drawn.Pos.X, want, alpha)
			}
			lastX = drawn.Pos.X
			draws++
		},
	}
	app := startLoop(t, loop)
	app.Advance(time.Second)
	if updates == 0 || draws <= updates/2 {
		t.Fatalf("updates=%d draws=%d, want both to run", updates, draws)
	}
}
