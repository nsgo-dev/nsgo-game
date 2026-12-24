package scene3d_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

func TestAsymmetricProjectionMatchesOffCenter(t *testing.T) {
	const (
		tanL = float32(-0.75)
		tanR = float32(0.45)
		tanB = float32(-0.55)
		tanT = float32(0.65)
		near = float32(0.2)
		far  = float32(150.0)
	)

	pZO := scene3d.AsymmetricPerspectiveProjection(tanL, tanR, tanB, tanT, near, far)
	wantZO := math3d.PerspectiveOffCenter(tanL*near, tanR*near, tanB*near, tanT*near, near, far)
	if got := pZO.FullMatrix(); got != wantZO {
		t.Fatalf("Asymmetric FullMatrix [0,1] = %v, want %v", got, wantZO)
	}
	if got := pZO.Matrix(); got != wantZO {
		t.Fatalf("Asymmetric Matrix [0,1] = %v, want %v", got, wantZO)
	}

	pRev := scene3d.AsymmetricPerspectiveReversedProjection(tanL, tanR, tanB, tanT, near, far)
	wantRev := math3d.PerspectiveOffCenterReversedZO(tanL*near, tanR*near, tanB*near, tanT*near, near, far)
	if got := pRev.FullMatrix(); got != wantRev {
		t.Fatalf("Asymmetric FullMatrix reversed-Z = %v, want %v", got, wantRev)
	}
	if got := pRev.Matrix(); got != wantRev {
		t.Fatalf("Asymmetric Matrix reversed-Z = %v, want %v", got, wantRev)
	}

	// Infinite far plane with reversed-Z.
	pInf := scene3d.AsymmetricPerspectiveReversedProjection(tanL, tanR, tanB, tanT, near, float32(math.Inf(1)))
	wantInf := math3d.PerspectiveOffCenterReversedZO(tanL*near, tanR*near, tanB*near, tanT*near, near, float32(math.Inf(1)))
	if got := pInf.FullMatrix(); got != wantInf {
		t.Fatalf("Asymmetric FullMatrix reversed-Z +Inf = %v, want %v", got, wantInf)
	}

	// Angles constructor (OpenXR XrFovf radians) matches tangents.
	angL, angR := float32(-0.72), float32(0.48)
	angB, angT := float32(-0.61), float32(0.53)
	pAng := scene3d.AsymmetricPerspectiveFromAngles(angL, angR, angB, angT, near, far)
	wantAng := math3d.PerspectiveOffCenter(
		float32(math.Tan(float64(angL)))*near,
		float32(math.Tan(float64(angR)))*near,
		float32(math.Tan(float64(angB)))*near,
		float32(math.Tan(float64(angT)))*near,
		near, far,
	)
	if got := pAng.Matrix(); !got.ApproxEqual(wantAng, 1e-6) {
		t.Fatalf("AsymmetricFromAngles Matrix = %v, want %v", got, wantAng)
	}
}

func TestAsymmetricProjectionFrustumAndRayRoundTrip(t *testing.T) {
	const (
		viewW = float32(800)
		viewH = float32(600)
		tanL  = float32(-0.85)
		tanR  = float32(0.35)
		tanB  = float32(-0.40)
		tanT  = float32(0.70)
		near  = float32(0.5)
		far   = float32(100.0)
	)

	rot := math3d.QuatFromEuler(0.18, -0.42, 0.11).Norm()
	pos := math3d.Vec3{X: 3.5, Y: 1.8, Z: 7.0}

	for _, reversedZ := range []bool{false, true} {
		name := "standard"
		if reversedZ {
			name = "reversedZ"
		}
		t.Run(name, func(t *testing.T) {
			proj := scene3d.AsymmetricPerspectiveProjection(tanL, tanR, tanB, tanT, near, far).WithReversedZ(reversedZ)
			cam := &scene3d.Camera{Pos: pos, Rot: rot, Projection: proj}

			// Verify WorldToScreen <-> ScreenRay round-trip across off-center corners and interior points.
			sampleUVs := [][2]float32{
				{0.05, 0.05},
				{0.95, 0.05},
				{0.05, 0.95},
				{0.95, 0.95},
				{0.50, 0.50},
				{0.23, 0.77},
			}
			for _, uv := range sampleUVs {
				sx, sy := uv[0]*viewW, uv[1]*viewH
				ray := cam.ScreenRay(sx, sy, viewW, viewH)
				if !(math.Abs(float64(ray.Dir.Len()-1)) <= 1e-4) {
					t.Fatalf("ScreenRay dir not unit: len=%v", ray.Dir.Len())
				}
				pt := ray.At(12.0)
				gotScreen, depth, visible := cam.WorldToScreen(pt, viewW, viewH)
				if !visible {
					t.Fatalf("uv=%v: point %v along ray reported not visible (screen=%v depth=%v)", uv, pt, gotScreen, depth)
				}
				if !(math.Abs(float64(gotScreen.X-sx)) <= 1e-2) || !(math.Abs(float64(gotScreen.Y-sy)) <= 1e-2) {
					t.Fatalf("uv=%v: WorldToScreen = (%v, %v), want (%v, %v)", uv, gotScreen.X, gotScreen.Y, sx, sy)
				}
				if !(depth > 0) || !(depth < 1) {
					t.Fatalf("uv=%v: depth = %v, want in (0, 1)", uv, depth)
				}
				if !cam.Frustum().ContainsPoint(pt) {
					t.Fatalf("uv=%v: point %v inside frustum rejected by Frustum()", uv, pt)
				}
			}

			// Verify frustum tightly matches asymmetric left/right/bottom/top edges in view space at z = -10.
			f := cam.Frustum()
			const d = float32(10.0)
			toWorld := func(vx, vy, vz float32) math3d.Vec3 {
				return pos.Add(rot.RotateVec3(math3d.Vec3{X: vx, Y: vy, Z: vz}))
			}
			inside := []math3d.Vec3{
				toWorld((tanL+0.05)*d, 0, -d),
				toWorld((tanR-0.05)*d, 0, -d),
				toWorld(0, (tanB+0.05)*d, -d),
				toWorld(0, (tanT-0.05)*d, -d),
			}
			outside := []math3d.Vec3{
				toWorld((tanL-0.05)*d, 0, -d),
				toWorld((tanR+0.05)*d, 0, -d),
				toWorld(0, (tanB-0.05)*d, -d),
				toWorld(0, (tanT+0.05)*d, -d),
				toWorld(0, 0, -(near - 0.1)),
				toWorld(0, 0, -(far + 1.0)),
			}
			for i, p := range inside {
				if !f.ContainsPoint(p) {
					t.Errorf("inside[%d] %v should be inside asymmetric frustum", i, p)
				}
			}
			for i, p := range outside {
				if f.ContainsPoint(p) {
					t.Errorf("outside[%d] %v should be outside asymmetric frustum", i, p)
				}
			}
		})
	}
}

func TestAsymmetricProjectionValidationAndGuards(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))

	// Invalid tangents fall back cleanly to default symmetric perspective (finite, invertible).
	badCases := []scene3d.Projection{
		scene3d.AsymmetricPerspectiveProjection(0.5, -0.5, -0.5, 0.5, 0.1, 100), // left > right
		scene3d.AsymmetricPerspectiveProjection(0.5, 0.5, -0.5, 0.5, 0.1, 100),  // left == right
		scene3d.AsymmetricPerspectiveProjection(-0.5, 0.5, 0.5, -0.5, 0.1, 100), // bottom > top
		scene3d.AsymmetricPerspectiveProjection(nan, 0.5, -0.5, 0.5, 0.1, 100),  // NaN tangent
		scene3d.AsymmetricPerspectiveProjection(-0.5, inf, -0.5, 0.5, 0.1, 100), // Inf tangent
		scene3d.AsymmetricPerspectiveProjection(-0.5, 0.5, -0.5, 0.5, nan, nan), // NaN near/far
		scene3d.AsymmetricPerspectiveProjection(-0.5, 0.5, -0.5, 0.5, 10, 5),    // far < near
		scene3d.AsymmetricPerspectiveFromAngles(-2.0, 0.5, -0.5, 0.5, 0.1, 100), // angle <= -pi/2
		scene3d.CustomProjection(math3d.Mat4{}, 0.1, 100, false),                // singular custom matrix
		scene3d.CustomProjection(math3d.Mat4{0: nan}, 0.1, 100, false),          // NaN custom matrix
	}
	for i, p := range badCases {
		m := p.Matrix()
		for j, v := range m {
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
				t.Errorf("badCase[%d]: non-finite Matrix[%d] = %v", i, j, v)
			}
		}
		if _, ok := m.Inverse(); !ok {
			t.Errorf("badCase[%d]: Matrix is not invertible: %v", i, m)
		}
	}

	// SetAsymmetricAngles / SetAsymmetricTangents reject bad inputs without mutating p.
	p := scene3d.PerspectiveProjection(math3d.DegToRad(60), 1.5, 0.1, 100)
	orig := p
	if err := p.SetAsymmetricAngles(0.3, -0.3, -0.5, 0.5); err == nil {
		t.Fatal("SetAsymmetricAngles accepted left > right")
	}
	if err := p.SetAsymmetricAngles(-math.Pi*0.5, 0.5, -0.5, 0.5); err == nil {
		t.Fatal("SetAsymmetricAngles accepted -pi/2")
	}
	if err := p.SetAsymmetricTangents(nan, 0.5, -0.5, 0.5); err == nil {
		t.Fatal("SetAsymmetricTangents accepted NaN")
	}
	if p != orig {
		t.Fatalf("failed setters mutated Projection: got %+v, want %+v", p, orig)
	}

	// Valid CustomProjection returns exact matrix.
	customM := math3d.PerspectiveOffCenter(-0.12, 0.08, -0.09, 0.11, 0.1, 50)
	cp := scene3d.CustomProjection(customM, 0.1, 50, false)
	if got := cp.FullMatrix(); got != customM {
		t.Fatalf("CustomProjection FullMatrix = %v, want %v", got, customM)
	}
}

func TestAsymmetricProjectionLerp(t *testing.T) {
	sym := scene3d.PerspectiveProjection(math3d.DegToRad(90), 1.0, 0.1, 100) // tangents -1..1, -1..1
	asym := scene3d.AsymmetricPerspectiveProjection(-0.6, 0.2, -0.8, 0.4, 0.1, 100)
	mid := sym.Lerp(asym, 0.5)
	if !mid.Asymmetric {
		t.Fatal("Lerp between symmetric and asymmetric should produce Asymmetric=true")
	}
	if !math3d.ApproxEqual(mid.TanLeft, -0.8, 1e-5) || !math3d.ApproxEqual(mid.TanRight, 0.6, 1e-5) ||
		!math3d.ApproxEqual(mid.TanBottom, -0.9, 1e-5) || !math3d.ApproxEqual(mid.TanTop, 0.7, 1e-5) {
		t.Fatalf("Lerp tangents = (%v, %v, %v, %v), want (-0.8, 0.6, -0.9, 0.7)",
			mid.TanLeft, mid.TanRight, mid.TanBottom, mid.TanTop)
	}
}

func TestStereoCameraZeroParallaxAndParallaxSign(t *testing.T) {
	const (
		viewW = float32(1024)
		viewH = float32(768)
		ipd   = float32(0.064)
		focus = float32(8.0)
	)

	orientations := []struct {
		name string
		pos  math3d.Vec3
		rot  math3d.Quat
		revZ bool
	}{
		{"identity", math3d.Vec3{Y: 1.6, Z: 5}, math3d.QuatIdentity(), false},
		{"rotated_tilted", math3d.Vec3{X: -4.2, Y: 2.3, Z: 9.1}, math3d.QuatFromEuler(0.35, -0.8, 0.22).Norm(), false},
		{"rotated_reversedZ", math3d.Vec3{X: 1.5, Y: -0.7, Z: 3.0}, math3d.QuatFromEuler(-0.25, 1.1, -0.15).Norm(), true},
	}

	for _, tc := range orientations {
		t.Run(tc.name, func(t *testing.T) {
			center := scene3d.NewPerspectiveCamera(tc.pos, math3d.DegToRad(60), viewW/viewH, 0.1, 200)
			center.Rot = tc.rot
			center.Projection.ReversedZ = tc.revZ

			stereo := scene3d.NewStereoCamera()
			stereo.EyeSeparation = ipd
			stereo.Focus = focus
			stereo.Update(center)

			// Eye separation equals exact IPD along center.Right().
			delta := stereo.Right.Pos.Sub(stereo.Left.Pos)
			wantDelta := center.Right().Scale(ipd)
			if !(delta.Sub(wantDelta).Len() <= 1e-5) {
				t.Fatalf("Right.Pos - Left.Pos = %v, want %v", delta, wantDelta)
			}
			midPos := stereo.Left.Pos.Add(stereo.Right.Pos).Scale(0.5)
			if !(midPos.Sub(center.Pos).Len() <= 1e-5) {
				t.Fatalf("eye midpoint = %v, want %v", midPos, center.Pos)
			}

			fwd, right, up := center.Forward(), center.Right(), center.Up()

			// Any point on the plane at distance Focus must have exact zero parallax (identical screen X, Y, depth).
			focusPoints := []math3d.Vec3{
				center.Pos.Add(fwd.Scale(focus)),
				center.Pos.Add(fwd.Scale(focus)).Add(right.Scale(1.7)).Add(up.Scale(-0.9)),
				center.Pos.Add(fwd.Scale(focus)).Add(right.Scale(-2.1)).Add(up.Scale(1.3)),
			}
			for i, pt := range focusPoints {
				ls, ld, lv := stereo.Left.WorldToScreen(pt, viewW, viewH)
				rs, rd, rv := stereo.Right.WorldToScreen(pt, viewW, viewH)
				cs, cd, cv := center.WorldToScreen(pt, viewW, viewH)
				if !lv || !rv || !cv {
					t.Fatalf("focusPoints[%d]: expected visible in all views (L=%v R=%v C=%v)", i, lv, rv, cv)
				}
				if !(math.Abs(float64(ls.X-rs.X)) <= 1e-3) || !(math.Abs(float64(ls.Y-rs.Y)) <= 1e-3) {
					t.Fatalf("focusPoints[%d]: non-zero parallax L=%v R=%v (center=%v)", i, ls, rs, cs)
				}
				if !(math.Abs(float64(ls.X-cs.X)) <= 1e-3) || !(math.Abs(float64(ls.Y-cs.Y)) <= 1e-3) {
					t.Fatalf("focusPoints[%d]: eyes=%v diverge from center=%v", i, ls, cs)
				}
				if !(math.Abs(float64(ld-rd)) <= 1e-5) || !(math.Abs(float64(ld-cd)) <= 1e-5) {
					t.Fatalf("focusPoints[%d]: depths L=%v R=%v C=%v", i, ld, rd, cd)
				}
			}

			// Point behind Focus has positive (uncrossed) parallax: right screen X > left screen X.
			farPt := center.Pos.Add(fwd.Scale(focus * 2.5))
			lFar, _, _ := stereo.Left.WorldToScreen(farPt, viewW, viewH)
			rFar, _, _ := stereo.Right.WorldToScreen(farPt, viewW, viewH)
			if !(rFar.X > lFar.X) {
				t.Fatalf("behind Focus: expected positive parallax (R.X > L.X), got L.X=%v R.X=%v", lFar.X, rFar.X)
			}

			// Point in front of Focus has negative (crossed) parallax: right screen X < left screen X.
			nearPt := center.Pos.Add(fwd.Scale(focus * 0.4))
			lNear, _, _ := stereo.Left.WorldToScreen(nearPt, viewW, viewH)
			rNear, _, _ := stereo.Right.WorldToScreen(nearPt, viewW, viewH)
			if !(rNear.X < lNear.X) {
				t.Fatalf("in front of Focus: expected negative parallax (R.X < L.X), got L.X=%v R.X=%v", lNear.X, rNear.X)
			}
		})
	}
}

func TestStereoCameraEdgeCasesAndParentedScaledNode(t *testing.T) {
	// Zero-value StereoCamera and invalid/non-finite parameters.
	var sc scene3d.StereoCamera
	sc.EyeSeparation = float32(math.NaN())
	sc.Focus = float32(math.NaN())
	center := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 4}, math3d.DegToRad(50), 16.0/9.0, 0.1, 100)
	sc.Update(center)
	if sc.Left == nil || sc.Right == nil {
		t.Fatal("Update did not allocate Left/Right cameras")
	}
	if sc.Left.Pos != center.Pos || sc.Right.Pos != center.Pos {
		t.Fatalf("NaN EyeSeparation should clamp to 0: L=%v R=%v", sc.Left.Pos, sc.Right.Pos)
	}

	// Nil center is a safe no-op.
	sc.Update(nil)

	// Orthographic center camera keeps orthographic projection and shifts eye positions.
	ortho := scene3d.NewOrthographicCamera(math3d.Vec3{X: 1, Y: 2, Z: 3}, 10, 1.5, 0.1, 100)
	scOrtho := scene3d.NewStereoCamera()
	scOrtho.Update(ortho)
	if scOrtho.Left.Projection.Kind != scene3d.ProjectionOrthographic || scOrtho.Right.Projection.Kind != scene3d.ProjectionOrthographic {
		t.Fatal("orthographic center camera should keep orthographic eye projections")
	}
	if diff := scOrtho.Right.Pos.Sub(scOrtho.Left.Pos).Len(); !math3d.ApproxEqual(diff, scene3d.DefaultStereoEyeSeparation, 1e-6) {
		t.Fatalf("ortho eye separation = %v, want %v", diff, scene3d.DefaultStereoEyeSeparation)
	}

	// Asymmetric center camera preserves asymmetry while converging at Focus.
	asymCenter := &scene3d.Camera{
		Pos:        math3d.Vec3{Z: 5},
		Rot:        math3d.QuatIdentity(),
		Projection: scene3d.AsymmetricPerspectiveProjection(-0.7, 0.5, -0.4, 0.6, 0.1, 100),
	}
	scAsym := scene3d.NewStereoCamera()
	scAsym.Focus = 6.0
	scAsym.Update(asymCenter)
	focusPt := math3d.Vec3{X: 0.4, Y: -0.3, Z: 5 - 6.0}
	ls, _, _ := scAsym.Left.WorldToScreen(focusPt, 800, 600)
	rs, _, _ := scAsym.Right.WorldToScreen(focusPt, 800, 600)
	if !(math.Abs(float64(ls.X-rs.X)) <= 1e-3) || !(math.Abs(float64(ls.Y-rs.Y)) <= 1e-3) {
		t.Fatalf("asymmetric center stereo failed zero parallax at Focus: L=%v R=%v", ls, rs)
	}

	// Parented + scaled camera node via UpdateFromNode preserves exact world-space IPD.
	scene := scene3d.NewScene()
	parent := scene3d.NewNode("rig")
	parent.Local.Pos = math3d.Vec3{X: 2, Y: 1, Z: 3}
	parent.Local.Rot = math3d.QuatFromAxisAngle(math3d.Vec3Up(), math3d.DegToRad(90))
	parent.Local.Scale = math3d.Vec3{X: 2, Y: 2, Z: 2}
	scene.Root().AddChild(parent)

	camNode := scene3d.NewNode("cam")
	camNode.Local.Pos = math3d.Vec3{X: 0, Y: 0.5, Z: 1}
	parent.AddChild(camNode)

	scNode := scene3d.NewStereoCamera()
	scNode.EyeSeparation = 0.08
	scNode.Focus = 5.0
	scNode.UpdateFromNode(camNode, center)

	eyeDist := scNode.Right.Pos.Sub(scNode.Left.Pos).Len()
	if !math3d.ApproxEqual(eyeDist, 0.08, 1e-5) {
		t.Fatalf("parented scaled node eye distance = %v, want 0.08", eyeDist)
	}
	// Parent rotated +90 deg around Y: local +X maps to world -Z.
	eyeDir := scNode.Right.Pos.Sub(scNode.Left.Pos).Norm()
	if !(eyeDir.Sub(math3d.Vec3{Z: -1}).Len() <= 1e-4) {
		t.Fatalf("parented scaled node eye axis = %v, want (0, 0, -1)", eyeDir)
	}
}

func TestStereoCameraCustomShiftRegionAndGuards(t *testing.T) {
	const (
		viewW = float32(640)
		viewH = float32(480)
		ipd   = float32(0.08)
		focus = float32(6.0)
	)

	// 1. CustomProjection converges exactly at Focus without mutating center.
	customM := math3d.PerspectiveOffCenter(-0.08, 0.06, -0.05, 0.07, 0.1, 100)
	centerCustom := &scene3d.Camera{
		Pos:        math3d.Vec3{X: 1, Y: 2, Z: 5},
		Rot:        math3d.QuatFromEuler(0.1, -0.3, 0.05).Norm(),
		Projection: scene3d.CustomProjection(customM, 0.1, 100, false),
	}
	origCustom := *centerCustom
	scCustom := scene3d.NewStereoCamera()
	scCustom.EyeSeparation = ipd
	scCustom.Focus = focus
	scCustom.Update(centerCustom)
	if *centerCustom != origCustom {
		t.Fatalf("StereoCamera.Update mutated center camera: got %+v, want %+v", *centerCustom, origCustom)
	}
	focusPt := centerCustom.Pos.Add(centerCustom.Forward().Scale(focus)).Add(centerCustom.Right().Scale(0.6))
	ls, _, lv := scCustom.Left.WorldToScreen(focusPt, viewW, viewH)
	rs, _, rv := scCustom.Right.WorldToScreen(focusPt, viewW, viewH)
	if !lv || !rv || !(math.Abs(float64(ls.X-rs.X)) <= 1e-3) || !(math.Abs(float64(ls.Y-rs.Y)) <= 1e-3) {
		t.Fatalf("CustomProjection stereo zero-parallax failed: L=%v(%v) R=%v(%v)", ls, lv, rs, rv)
	}

	// 2. ShiftX/ShiftY and Region compose cleanly with StereoCamera (exact zero parallax at Focus, Region preserved).
	centerShift := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 5}, math3d.DegToRad(50), viewW/viewH, 0.1, 100)
	centerShift.Projection.ShiftX = 0.12
	centerShift.Projection.ShiftY = -0.08
	centerShift.Projection.Region = scene3d.ProjectionRegion{MinX: 0.1, MinY: 0.15, MaxX: 0.9, MaxY: 0.85}
	origShift := *centerShift
	scShift := scene3d.NewStereoCamera()
	scShift.EyeSeparation = ipd
	scShift.Focus = focus
	scShift.Update(centerShift)
	if *centerShift != origShift {
		t.Fatal("StereoCamera.Update mutated shifted center camera")
	}
	if scShift.Left.Projection.Region != origShift.Projection.Region || scShift.Right.Projection.Region != origShift.Projection.Region {
		t.Fatalf("Region not preserved: L=%+v R=%+v", scShift.Left.Projection.Region, scShift.Right.Projection.Region)
	}
	ptShift := centerShift.Pos.Add(centerShift.Forward().Scale(focus))
	ls, _, _ = scShift.Left.WorldToScreen(ptShift, viewW, viewH)
	rs, _, _ = scShift.Right.WorldToScreen(ptShift, viewW, viewH)
	if !(math.Abs(float64(ls.X-rs.X)) <= 1e-3) || !(math.Abs(float64(ls.Y-rs.Y)) <= 1e-3) {
		t.Fatalf("shifted+region stereo zero-parallax failed: L=%v R=%v", ls, rs)
	}

	// 3. Negative-scaled parent node and NaN local transform in UpdateFromNode stay finite and do not mutate center.
	scene := scene3d.NewScene()
	negParent := scene3d.NewNode("neg")
	negParent.Local.Scale = math3d.Vec3{X: -1, Y: 1, Z: 1}
	negParent.Local.Rot = math3d.QuatFromAxisAngle(math3d.Vec3Up(), math3d.DegToRad(30))
	scene.Root().AddChild(negParent)
	camNode := scene3d.NewNode("cam")
	negParent.AddChild(camNode)

	scNeg := scene3d.NewStereoCamera()
	scNeg.EyeSeparation = ipd
	scNeg.UpdateFromNode(camNode, centerShift)
	if *centerShift != origShift {
		t.Fatal("UpdateFromNode mutated center camera")
	}
	if sep := scNeg.Right.Pos.Sub(scNeg.Left.Pos).Len(); !math3d.ApproxEqual(sep, ipd, 1e-5) {
		t.Fatalf("negative-scaled parent eye separation = %v, want %v", sep, ipd)
	}

	nanNode := scene3d.NewNode("nan")
	nanNode.Local.Scale = math3d.Vec3{X: float32(math.NaN()), Y: 1, Z: 1}
	nanNode.Local.Rot = math3d.QuatIdentity()
	scene.Root().AddChild(nanNode)
	scNaN := scene3d.NewStereoCamera()
	scNaN.UpdateFromNode(nanNode, nil)
	for _, v := range []float32{scNaN.Left.Rot.X, scNaN.Left.Rot.Y, scNaN.Left.Rot.Z, scNaN.Left.Rot.W} {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			t.Fatalf("UpdateFromNode with NaN scale produced non-finite rotation %+v", scNaN.Left.Rot)
		}
	}

	// 4. Extreme tangent overflow in FullMatrix falls back cleanly to a finite invertible matrix.
	overflowProj := scene3d.AsymmetricPerspectiveProjection(-1e38, 1e38, -1e38, 1e38, 10, 100)
	overflowProj.ShiftX = 1e5
	m := overflowProj.FullMatrix()
	for i, v := range m {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			t.Fatalf("overflow asymmetric FullMatrix[%d] = %v, want finite fallback", i, v)
		}
	}
	if _, ok := m.Inverse(); !ok {
		t.Fatalf("overflow asymmetric FullMatrix is singular: %v", m)
	}
}
