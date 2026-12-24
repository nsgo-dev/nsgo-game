package render3d_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestGizmoLocalOrientationPlanarScaleAndScreenRotateRing(t *testing.T) {
	// Rotate gizmo +90° around Y: local +X -> world -Z, local +Y -> world +Y, local +Z -> world +X.
	rotY90 := math3d.QuatFromAxisAngle(math3d.Vec3Up(), math.Pi/2)
	origin := math3d.Vec3{X: 2, Y: 1, Z: -3}
	const scale = float32(2.0)

	g := render3d.Gizmo{
		Orientation: rotY90,
		ViewDir:     math3d.Vec3UnitZ(),
	}

	// 1. Local-space translate pick & drag along local X (world -Z).
	localXRay := math3d.Ray{
		Origin: origin.Add(math3d.Vec3{X: 5, Z: -1.0}), // halfway along local +X = world -Z
		Dir:    math3d.Vec3{X: -1},
	}
	axis, hitT := g.PickAxis(localXRay, origin, scale, render3d.GizmoTranslate)
	if axis != render3d.AxisX || !(hitT > 0) {
		t.Fatalf("local translate PickAxis = (%v, %v), want AxisX", axis, hitT)
	}
	r0 := math3d.Ray{Origin: origin.Add(math3d.Vec3{X: 5, Z: -1.0}), Dir: math3d.Vec3{X: -1}}
	r1 := math3d.Ray{Origin: origin.Add(math3d.Vec3{X: 5, Z: -2.6}), Dir: math3d.Vec3{X: -1}}
	delta := g.DragTranslate(origin, render3d.AxisX, r0, r1, 0.5) // -1.6 along world Z -> +1.6 along local X -> snaps to +1.5 along world -Z
	wantDelta := math3d.Vec3{Z: -1.5}
	if !delta.ApproxEqual(wantDelta, 1e-4) {
		t.Fatalf("local DragTranslate AxisX = %v, want %v", delta, wantDelta)
	}

	// 2. Planar scale handles (AxisXY, AxisXZ, AxisYZ) drawn & picked in local space.
	scaleSegs := g.Segments(origin, scale, render3d.GizmoScale)
	hasXY, hasXZ, hasYZ := false, false, false
	for _, s := range scaleSegs {
		switch s.Axis {
		case render3d.AxisXY:
			hasXY = true
		case render3d.AxisXZ:
			hasXZ = true
		case render3d.AxisYZ:
			hasYZ = true
		}
	}
	if !hasXY || !hasXZ || !hasYZ {
		t.Fatalf("scaleSegments missing planar handles: XY=%v XZ=%v YZ=%v", hasXY, hasXZ, hasYZ)
	}
	// Local XY plane lies in world (-Z, +Y) plane (normal = local +Z = world +X).
	// Center of planar square at (0.185*2, 0.185*2) = (0.37, 0.37) -> world (0, +0.37, -0.37).
	scaleXYRay := math3d.Ray{
		Origin: origin.Add(math3d.Vec3{X: 5, Y: 0.37, Z: -0.37}),
		Dir:    math3d.Vec3{X: -1},
	}
	sAxis, _ := g.PickAxis(scaleXYRay, origin, scale, render3d.GizmoScale)
	if sAxis != render3d.AxisXY {
		t.Fatalf("local planar scale PickAxis = %v, want AxisXY", sAxis)
	}
	sr0 := scaleXYRay
	sr1 := math3d.Ray{
		Origin: origin.Add(math3d.Vec3{X: 5, Y: 1.37, Z: -0.87}), // local dX=+0.5, dY=+1.0
		Dir:    math3d.Vec3{X: -1},
	}
	sDelta := g.DragScale(origin, render3d.AxisXY, sr0, sr1, 0.25)
	if !sDelta.ApproxEqual(math3d.Vec3{X: 0.5, Y: 1.0, Z: 0}, 1e-4) {
		t.Fatalf("local DragScale AxisXY = %v, want (0.5, 1.0, 0)", sDelta)
	}

	// 3. View-aligned outer rotate ring (AxisScreen) at radius 1.2 * scale = 2.4.
	rotSegs := g.Segments(origin, scale, render3d.GizmoRotate)
	if len(rotSegs) != 32*4 {
		t.Fatalf("GizmoRotate with ViewDir emitted %d segments, want %d", len(rotSegs), 32*4)
	}
	screenRingRay := math3d.Ray{
		Origin: origin.Add(math3d.Vec3{X: 2.4, Z: 6}),
		Dir:    math3d.Vec3{Z: -1},
	}
	rAxis, _ := g.PickAxis(screenRingRay, origin, scale, render3d.GizmoRotate)
	if rAxis != render3d.AxisScreen {
		t.Fatalf("outer screen ring PickAxis = %v, want AxisScreen", rAxis)
	}
	rotEnd := math3d.Ray{
		Origin: origin.Add(math3d.Vec3{Y: 2.4, Z: 6}),
		Dir:    math3d.Vec3{Z: -1},
	}
	ang := g.DragRotate(origin, render3d.AxisScreen, screenRingRay, rotEnd, 0)
	if !math3d.ApproxEqual(ang, math.Pi/2, 1e-4) {
		t.Fatalf("DragRotate AxisScreen = %v deg, want 90 deg", math3d.RadToDeg(ang))
	}
	q := g.DragRotateQuat(origin, render3d.AxisScreen, screenRingRay, rotEnd, 0)
	if !q.RotateVec3(math3d.Vec3UnitX()).ApproxEqual(math3d.Vec3UnitY(), 1e-4) {
		t.Fatalf("DragRotateQuat AxisScreen did not rotate +X to +Y: %v", q.RotateVec3(math3d.Vec3UnitX()))
	}
}

func TestGizmoCameraScaleAndDrawTransformControls(t *testing.T) {
	// Perspective camera: GizmoCameraScale scales linearly with depth to keep screen fraction constant.
	persp := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 10}, math3d.DegToRad(60), 16.0/9.0, 0.1, 200)
	s10 := render3d.GizmoCameraScale(persp, math3d.Vec3Zero(), 0.15)
	s20 := render3d.GizmoCameraScale(persp, math3d.Vec3{Z: -10}, 0.15)
	if !math3d.ApproxEqual(s20, 2*s10, 1e-4) {
		t.Fatalf("perspective GizmoCameraScale did not double at 2x depth: d=10 -> %v, d=20 -> %v", s10, s20)
	}
	// Exact check: visibleHeight at d=10 with 60° FOV is 2*10*tan(30°) = 11.547, *0.15 = 1.732.
	wantS10 := float32(2 * 10 * math.Tan(math.Pi/6) * 0.15)
	if !math3d.ApproxEqual(s10, wantS10, 1e-4) {
		t.Fatalf("perspective GizmoCameraScale(d=10) = %v, want %v", s10, wantS10)
	}

	// Orthographic camera: GizmoCameraScale depends only on OrthoHeight, invariant to distance.
	ortho := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 10}, 20, 16.0/9.0, 0.1, 200)
	so1 := render3d.GizmoCameraScale(ortho, math3d.Vec3Zero(), 0.2)
	so2 := render3d.GizmoCameraScale(ortho, math3d.Vec3{Z: -40}, 0.2)
	if !math3d.ApproxEqual(so1, 4.0, 1e-4) || !math3d.ApproxEqual(so2, 4.0, 1e-4) {
		t.Fatalf("ortho GizmoCameraScale = (%v, %v), want (4, 4)", so1, so2)
	}

	// Projection.Zoom divides visible height for perspective, asymmetric perspective, symmetric ortho, and asymmetric ortho.
	perspZoom := *persp
	perspZoom.Projection.Zoom = 2
	if got := render3d.GizmoCameraScale(&perspZoom, math3d.Vec3Zero(), 0.15); !math3d.ApproxEqual(got, s10/2, 1e-4) {
		t.Fatalf("perspective Zoom=2 GizmoCameraScale = %v, want %v", got, s10/2)
	}

	asymPersp := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 10}, math3d.DegToRad(60), 1, 0.1, 200)
	asymPersp.Projection = scene3d.AsymmetricPerspectiveProjection(-0.5, 1.0, -0.4, 0.8, 0.1, 200).WithZoom(2)
	wantAsymPersp := float32(10 * (0.8 - (-0.4)) / 2 * 0.15)
	if got := render3d.GizmoCameraScale(asymPersp, math3d.Vec3Zero(), 0.15); !math3d.ApproxEqual(got, wantAsymPersp, 1e-4) {
		t.Fatalf("asymmetric perspective Zoom=2 GizmoCameraScale = %v, want %v", got, wantAsymPersp)
	}

	orthoZoom := *ortho
	orthoZoom.Projection.Zoom = 4
	if got := render3d.GizmoCameraScale(&orthoZoom, math3d.Vec3Zero(), 0.2); !math3d.ApproxEqual(got, 1.0, 1e-4) {
		t.Fatalf("ortho Zoom=4 GizmoCameraScale = %v, want 1", got)
	}

	asymOrtho := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 10}, 20, 1, 0.1, 200)
	asymOrtho.Projection = scene3d.AsymmetricOrthographicProjection(-2, 6, -1, 7, 0.1, 200).WithZoom(2)
	// OrthoTop - OrthoBottom = 8; / Zoom(2) = 4; * 0.25 = 1.0.
	if got := render3d.GizmoCameraScale(asymOrtho, math3d.Vec3Zero(), 0.25); !math3d.ApproxEqual(got, 1.0, 1e-4) {
		t.Fatalf("asymmetric ortho Zoom=2 GizmoCameraScale = %v, want 1", got)
	}

	// Invalid inputs fall back safely.
	if s := render3d.GizmoCameraScale(nil, math3d.Vec3Zero(), 0.15); s != 1 {
		t.Fatalf("nil cam GizmoCameraScale = %v, want 1", s)
	}
	if s := render3d.GizmoCameraScale(persp, math3d.Vec3{X: float32(math.NaN())}, 0.15); s != 1 {
		t.Fatalf("NaN pos GizmoCameraScale = %v, want 1", s)
	}

	// DrawTransformControls renders rotated local scale gizmo into core.Canvas cleanly.
	node := scene3d.NewNode("target")
	node.SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3Up(), math3d.DegToRad(35)))
	tc := scene3d.NewTransformControls()
	tc.Attach(node)
	tc.Mode = scene3d.TransformRotate
	tc.Space = scene3d.TransformSpaceLocal

	viewport := core.Bounds{Size: core.Size{Width: 400, Height: 300}}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.Canvas{
			TestID: "tc",
			Style:  core.Style{Width: core.Pt(400), Height: core.Pt(300)},
			Draw: func(d *core.Drawing, _ core.Size) {
				render3d.DrawTransformControls(d, persp, viewport, tc)
			},
		}
	})
	var lineTos int
	for _, op := range app.Find("tc").Ops {
		if op.Kind == core.DrawLineTo {
			lineTos++
		}
	}
	// 4 rings (X, Y, Z + Screen) * 32 segments = 128 lines.
	if lineTos != 128 {
		t.Fatalf("DrawTransformControls DrawLineTo count = %d, want 128", lineTos)
	}
}

func TestGizmoNonFiniteScaleHorizonAndGrazingGuards(t *testing.T) {
	var g render3d.Gizmo
	origin := math3d.Vec3Zero()
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))

	// 1. Non-finite scale (NaN, +Inf) falls back to 1 in AppendSegments and PickAxis.
	for _, badScale := range []float32{nan, inf} {
		segs := g.Segments(origin, badScale, render3d.GizmoTranslate)
		if len(segs) == 0 {
			t.Fatalf("scale=%v emitted 0 segments", badScale)
		}
		for _, s := range segs {
			if !s.A.IsFinite() || !s.B.IsFinite() {
				t.Fatalf("scale=%v emitted non-finite segment %+v", badScale, s)
			}
		}
		axis, _ := g.PickAxis(math3d.Ray{Origin: math3d.Vec3{X: 0.5, Z: 5}, Dir: math3d.Vec3{Z: -1}}, origin, badScale, render3d.GizmoTranslate)
		if axis != render3d.AxisX {
			t.Fatalf("PickAxis with scale=%v got %v, want AxisX", badScale, axis)
		}
	}

	// 2. DragTranslate rejects behind-camera closest point on axis (t_ray < 0) and nearly-parallel rays.
	rStart := math3d.Ray{Origin: math3d.Vec3{X: 0, Y: 2, Z: 8}, Dir: math3d.Vec3{X: 0, Y: -0.25, Z: -1}.Norm()}
	rAboveHorizon := math3d.Ray{Origin: math3d.Vec3{X: 0, Y: 2, Z: 8}, Dir: math3d.Vec3{X: 0, Y: 0.25, Z: -1}.Norm()}
	if d := g.DragTranslate(origin, render3d.AxisZ, rStart, rAboveHorizon, 0); d != math3d.Vec3Zero() {
		t.Fatalf("behind-camera axis DragTranslate = %v, want zero", d)
	}

	// 3. DragRotate rejects edge-on grazing rays (|dir·axis| < 0.02).
	rot0 := math3d.Ray{Origin: math3d.Vec3{X: 2, Y: 0, Z: 5}, Dir: math3d.Vec3{Z: -1}}
	rotGrazing := math3d.Ray{Origin: math3d.Vec3{X: 2, Y: 0, Z: 5}, Dir: math3d.Vec3{X: -1, Z: -0.005}.Norm()}
	if ang := g.DragRotate(origin, render3d.AxisZ, rot0, rotGrazing, 0); ang != 0 {
		t.Fatalf("grazing DragRotate = %v, want 0", ang)
	}

	// 4. DragScale AxisAll rejects grazing view-plane rays.
	s0 := math3d.Ray{Origin: math3d.Vec3{Z: 10}, Dir: math3d.Vec3{Z: -1}}
	sGrazing := math3d.Ray{Origin: math3d.Vec3{Z: 10}, Dir: math3d.Vec3{X: 1, Z: -0.005}.Norm()}
	if sd := g.DragScale(origin, render3d.AxisAll, s0, sGrazing, 0); sd != math3d.Vec3Zero() {
		t.Fatalf("grazing AxisAll DragScale = %v, want zero", sd)
	}

	// 5. GizmoCameraScale falls back cleanly when Asymmetric tangents are inverted or infinite.
	asymCam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 10}, math3d.DegToRad(60), 1, 0.1, 100)
	asymCam.Projection.Asymmetric = true
	asymCam.Projection.TanLeft = 1
	asymCam.Projection.TanRight = -1 // invalid inverted horizontal tangents
	asymCam.Projection.TanBottom = -1
	asymCam.Projection.TanTop = inf
	wantFallback := float32(2 * 10 * math.Tan(math.Pi/6) * 0.15)
	if got := render3d.GizmoCameraScale(asymCam, origin, 0.15); !math3d.ApproxEqual(got, wantFallback, 1e-4) {
		t.Fatalf("invalid Asymmetric GizmoCameraScale = %v, want fallback %v", got, wantFallback)
	}
}
