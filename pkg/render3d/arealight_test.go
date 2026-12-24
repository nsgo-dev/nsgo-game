package render3d_test

import (
	"errors"
	"image"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestAreaLightAndClusterLightAreaValidation(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))

	base := render3d.AreaLight{
		Position:  math3d.Vec3{Y: 2},
		Direction: math3d.Vec3{Y: -1},
		Right:     math3d.Vec3{X: 1},
		Width:     2,
		Height:    1,
		Color:     math3d.Vec3{X: 1, Y: 0.9, Z: 0.8},
		Intensity: 20,
		Range:     0,
		LightMask: 0x3,
	}
	if err := base.Validate(); err != nil {
		t.Fatalf("valid AreaLight failed: %v", err)
	}
	cl, err := render3d.ClusterLightFromArea(base)
	if err != nil {
		t.Fatalf("ClusterLightFromArea: %v", err)
	}
	if cl.Kind != render3d.ClusterLightArea || cl.HalfWidth != 1 || cl.HalfHeight != 0.5 || cl.LightMask != 0x3 {
		t.Fatalf("unexpected ClusterLightFromArea: %+v", cl)
	}
	if !(cl.Range > 0) {
		t.Fatalf("derived range = %v, want > 0", cl.Range)
	}
	if err := cl.Validate(); err != nil {
		t.Fatalf("converted ClusterLight failed Validate: %v", err)
	}

	badArea := []struct {
		name string
		edit func(*render3d.AreaLight)
	}{
		{"nan_pos", func(l *render3d.AreaLight) { l.Position.X = nan }},
		{"zero_dir", func(l *render3d.AreaLight) { l.Direction = math3d.Vec3{} }},
		{"nan_dir", func(l *render3d.AreaLight) { l.Direction.Y = nan }},
		{"zero_right", func(l *render3d.AreaLight) { l.Right = math3d.Vec3{} }},
		{"collinear_right", func(l *render3d.AreaLight) { l.Right = math3d.Vec3{Y: 2} }},
		{"collinear_right_scaled", func(l *render3d.AreaLight) { l.Right = math3d.Vec3{X: 1e-4, Y: 1e4} }},
		{"zero_width", func(l *render3d.AreaLight) { l.Width = 0 }},
		{"neg_height", func(l *render3d.AreaLight) { l.Height = -1 }},
		{"inf_width", func(l *render3d.AreaLight) { l.Width = inf }},
		{"neg_color", func(l *render3d.AreaLight) { l.Color.Z = -0.1 }},
		{"neg_intensity", func(l *render3d.AreaLight) { l.Intensity = -1 }},
		{"neg_range", func(l *render3d.AreaLight) { l.Range = -2 }},
	}
	for _, tc := range badArea {
		t.Run("area/"+tc.name, func(t *testing.T) {
			l := base
			tc.edit(&l)
			if err := l.Validate(); !errors.Is(err, render3d.ErrInvalidLight) {
				t.Fatalf("Validate = %v, want ErrInvalidLight", err)
			}
			if _, err := render3d.ClusterLightFromArea(l); !errors.Is(err, render3d.ErrInvalidLight) {
				t.Fatalf("ClusterLightFromArea = %v, want ErrInvalidLight", err)
			}
		})
	}

	validCL := render3d.NewAreaClusterLight(math3d.Vec3{Y: 2}, math3d.Vec3{Y: -1}, math3d.Vec3{X: 1}, math3d.Vec3One(), 10, 12, 2, 1)
	if err := validCL.Validate(); err != nil {
		t.Fatalf("NewAreaClusterLight failed Validate: %v", err)
	}
	badCL := []struct {
		name string
		edit func(*render3d.ClusterLight)
	}{
		{"zero_range", func(l *render3d.ClusterLight) { l.Range = 0 }},
		{"nan_dir", func(l *render3d.ClusterLight) { l.Direction.X = nan }},
		{"inf_right", func(l *render3d.ClusterLight) { l.Right.X = inf }},
		{"zero_half_width", func(l *render3d.ClusterLight) { l.HalfWidth = 0 }},
		{"neg_half_height", func(l *render3d.ClusterLight) { l.HalfHeight = -0.2 }},
		{"nan_half_width", func(l *render3d.ClusterLight) { l.HalfWidth = nan }},
	}
	for _, tc := range badCL {
		t.Run("cluster/"+tc.name, func(t *testing.T) {
			l := validCL
			tc.edit(&l)
			if err := l.Validate(); !errors.Is(err, render3d.ErrInvalidClusterLight) {
				t.Fatalf("Validate = %v, want ErrInvalidClusterLight", err)
			}
		})
	}
}

func TestAreaLightEnergyMatchesPointLightAndBackfaceZero(t *testing.T) {
	const (
		dist      = float32(5)
		intensity = float32(15)
		lightRng  = float32(40)
	)
	color := math3d.Vec3{X: 1, Y: 0.92, Z: 0.85}
	mat := render3d.PBRMaterial{
		BaseColor: math3d.Vec3{X: 0.8, Y: 0.8, Z: 0.8},
		Metallic:  0,
		Roughness: 1,
	}
	pt := render3d.NewPointClusterLight(math3d.Vec3{Y: dist}, color, intensity, lightRng)
	area := render3d.NewAreaClusterLight(math3d.Vec3{Y: dist}, math3d.Vec3{Y: -1}, math3d.Vec3{X: 1}, color, intensity, lightRng, 0.01, 0.01)

	worldPos := math3d.Vec3Zero()
	normal := math3d.Vec3Up()
	for _, tc := range []struct {
		name string
		view math3d.Vec3
	}{
		{"normal_view", math3d.Vec3{Y: 1}},
		{"angled_view", math3d.Vec3{X: 1, Y: 2, Z: 1}},
	} {
		want := render3d.ShadeClusteredPoint(worldPos, normal, tc.view, mat, render3d.LightRig{}, []render3d.ClusterLight{pt})
		got := render3d.ShadeClusteredPoint(worldPos, normal, tc.view, mat, render3d.LightRig{}, []render3d.ClusterLight{area})
		for _, ch := range []struct {
			name string
			g, w float32
		}{{"R", got.X, want.X}, {"G", got.Y, want.Y}, {"B", got.Z, want.Z}} {
			relErr := math.Abs(float64(ch.g-ch.w)) / math.Max(float64(ch.w), 1e-6)
			if !(relErr <= 0.01) {
				t.Errorf("%s %s: area=%v point=%v relErr=%.4f > 1%%", tc.name, ch.name, ch.g, ch.w, relErr)
			}
		}
	}

	// Off-axis point at 60 degrees from the emitter normal: cosine is 0.5, so irradiance is ~half a point light at the same distance.
	offPos := math3d.Vec3{X: dist * float32(math.Sin(math.Pi/3)), Y: dist * (1 - float32(math.Cos(math.Pi/3)))}
	toLight := math3d.Vec3{Y: dist}.Sub(offPos).Norm()
	ptOff := render3d.ShadeClusteredPoint(offPos, toLight, toLight, mat, render3d.LightRig{}, []render3d.ClusterLight{pt})
	areaOff := render3d.ShadeClusteredPoint(offPos, toLight, toLight, mat, render3d.LightRig{}, []render3d.ClusterLight{area})
	if relErr := math.Abs(float64(areaOff.X-0.5*ptOff.X)) / float64(ptOff.X); !(relErr <= 0.02) {
		t.Errorf("60-deg emitter cosine: area=%v, 0.5*point=%v (relErr=%.4f)", areaOff.X, 0.5*ptOff.X, relErr)
	}

	// A point behind the emitter plane receives exact zero light (both diffuse and glossy).
	backPos := math3d.Vec3{Y: dist + 1.0}
	for _, rough := range []float32{0.2, 1.0} {
		m := mat
		m.Roughness = rough
		gotBack := render3d.ShadeClusteredPoint(backPos, math3d.Vec3{Y: -1}, math3d.Vec3{Y: -1}, m, render3d.LightRig{}, []render3d.ClusterLight{area})
		if gotBack != (math3d.Vec3{}) {
			t.Errorf("point behind emitter plane (roughness %v) got %v, want zero", rough, gotBack)
		}
	}

	// Sub-underflow area (4*halfW*halfH == 0 in float32) must remain finite with no NaN/Inf.
	tiny := render3d.NewAreaClusterLight(math3d.Vec3{Y: dist}, math3d.Vec3{Y: -1}, math3d.Vec3{X: 1}, color, intensity, lightRng, 1e-25, 1e-25)
	gotTiny := render3d.ShadeClusteredPoint(worldPos, normal, math3d.Vec3{Y: 1}, mat, render3d.LightRig{}, []render3d.ClusterLight{tiny})
	for _, ch := range []float32{gotTiny.X, gotTiny.Y, gotTiny.Z} {
		if math.IsNaN(float64(ch)) || math.IsInf(float64(ch), 0) || !(ch >= 0) {
			t.Errorf("tiny area light produced non-finite or negative radiance: %v", gotTiny)
			break
		}
	}
}

// areaTestQuadMesh returns a small quad centered at pos facing normal n (orthogonal basis).
func areaTestQuadMesh(pos, normal math3d.Vec3, halfSize float32) render3d.Mesh {
	n := normal.Norm()
	ref := math3d.Vec3Up()
	if math.Abs(float64(n.Y)) > 0.9 {
		ref = math3d.Vec3{Z: 1}
	}
	u := ref.Cross(n).Norm().Scale(halfSize)
	v := n.Cross(u).Norm().Scale(halfSize)
	return render3d.Mesh{
		Positions: []math3d.Vec3{
			pos.Sub(u).Sub(v),
			pos.Add(u).Sub(v),
			pos.Add(u).Add(v),
			pos.Sub(u).Add(v),
		},
		Normals: []math3d.Vec3{n, n, n, n},
		UVs: []math3d.Vec2{
			{X: 0, Y: 1},
			{X: 1, Y: 1},
			{X: 1, Y: 0},
			{X: 0, Y: 0},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
}

func TestAreaLightCPUAndWGSLParity(t *testing.T) {
	const (
		viewW = 64
		viewH = 64
		near  = float32(0.1)
		far   = float32(50)
	)
	rig := render3d.LightRig{}
	// Area light at (0, 2, 0) emitting down (-Y), 2.4 wide along X, 1.2 tall along -Z.
	area := render3d.NewAreaClusterLight(
		math3d.Vec3{X: 0, Y: 2, Z: 0},
		math3d.Vec3{Y: -1},
		math3d.Vec3{X: 1},
		math3d.Vec3{X: 1.0, Y: 0.9, Z: 0.75},
		18, 12, 2.4, 1.2,
	)
	lights := []render3d.ClusterLight{area}

	// Test diverse normal angles (including tilted normals where 1, 2, or 3 light corners dip below the horizon),
	// distances (close, medium, near range cutoff, behind emitter plane), roughnesses and metallic.
	cases := []struct {
		name      string
		pos       math3d.Vec3
		normal    math3d.Vec3
		roughness float32
		metallic  float32
	}{
		{"facing_glossy", math3d.Vec3{X: 0, Y: 0, Z: 0.6}, math3d.Vec3{Y: 1}, 0.15, 0},
		{"facing_rough", math3d.Vec3{X: 0.4, Y: 0, Z: -0.3}, math3d.Vec3{Y: 1}, 0.95, 0},
		{"metal_specular", math3d.Vec3{X: -0.5, Y: 0, Z: 0.4}, math3d.Vec3{Y: 1}, 0.25, 1.0},
		{"clip_3_verts", math3d.Vec3{X: 0.5, Y: 1.4, Z: 0.3}, math3d.Vec3{X: -0.7, Y: 0.35, Z: -0.62}.Norm(), 0.6, 0},
		{"clip_4_verts_half", math3d.Vec3{X: 0, Y: 1.6, Z: 0}, math3d.Vec3{X: 1, Y: 0.2, Z: 0}.Norm(), 0.5, 0},
		{"clip_5_verts", math3d.Vec3{X: -0.6, Y: 1.5, Z: -0.2}, math3d.Vec3{X: 0.45, Y: 0.65, Z: 0.61}.Norm(), 0.4, 0},
		{"near_range_edge", math3d.Vec3{X: 0, Y: -8.5, Z: 0}, math3d.Vec3{Y: 1}, 0.5, 0},
		{"past_range", math3d.Vec3{X: 0, Y: -15, Z: 0}, math3d.Vec3{Y: 1}, 0.5, 0},
		{"behind_emitter", math3d.Vec3{X: 0, Y: 3.5, Z: 0}, math3d.Vec3{Y: -1}, 0.3, 0},
	}

	profiles := []struct {
		name        string
		cfg         render3d.ClusterConfig
		wantCluster bool
	}{
		{"clustered-storage", render3d.DefaultClusterConfig(), true},
		{"fallback-uniform", func() render3d.ClusterConfig { c := render3d.DefaultClusterConfig(); c.ForceFallback = true; return c }(), false},
	}

	for _, prof := range profiles {
		t.Run(prof.name, func(t *testing.T) {
			sr := gpu.NewSoftwareRenderer(viewW, viewH, gpu.FormatDepth24Plus)
			t.Cleanup(sr.Close)
			dev := sr.Device()
			sys, err := render3d.NewClusteredLightSystem(nil, dev, prof.cfg)
			if err != nil {
				t.Fatalf("NewClusteredLightSystem: %v", err)
			}
			t.Cleanup(func() { _ = sys.Close() })
			if sys.IsClustered() != prof.wantCluster {
				t.Fatalf("IsClustered = %v, want %v", sys.IsClustered(), prof.wantCluster)
			}
			g := newClusterTestGPU(t, nil, dev, sys)

			for _, tc := range cases {
				mat := render3d.PBRMaterial{
					BaseColor: math3d.Vec3{X: 0.75, Y: 0.75, Z: 0.75},
					Metallic:  tc.metallic,
					Roughness: tc.roughness,
				}
				// Place camera directly along normal + a slight tangent offset so the quad fills the center pixel cleanly.
				n := tc.normal.Norm()
				ref := math3d.Vec3{Z: 1}
				if math.Abs(float64(n.Z)) > 0.9 {
					ref = math3d.Vec3{X: 1}
				}
				tangent := ref.Cross(n).Norm()
				eye := tc.pos.Add(n.Scale(1.6)).Add(tangent.Scale(0.6))
				camUp := tangent.Cross(eye.Sub(tc.pos)).Norm()
				cam := scene3d.NewPerspectiveCamera(eye, math3d.DegToRad(35), 1, near, far)
				cam.LookAt(tc.pos, camUp)

				mesh, err := render3d.UploadMesh(nil, dev, areaTestQuadMesh(tc.pos, n, 0.2), render3d.MeshUpload{})
				if err != nil {
					t.Fatalf("UploadMesh(%s): %v", tc.name, err)
				}
				clusterTestUpdate(t, sys, dev, cam, viewW, viewH, rig, lights)
				g.cam.WriteCamera(cam)
				g.draw.Write(dev, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), mat))
				img := clusterTestRenderSoftware(t, sr, g, sys, mesh)
				_ = mesh.Close()

				// Intersect the exact center-pixel (32.5, 32.5) camera ray with the quad plane (tc.pos, n)
				// so CPU reference matches the exact worldPos interpolated by the GPU fragment shader.
				ndcX := (float32(viewW/2)+0.5)/float32(viewW)*2 - 1
				ndcY := 1 - (float32(viewH/2)+0.5)/float32(viewH)*2
				invVP, okInv := cam.ViewProj().Inverse()
				samplePos := tc.pos
				if okInv {
					unproj := func(z float32) math3d.Vec3 {
						h := invVP.MulVec4(math3d.Vec4{X: ndcX, Y: ndcY, Z: z, W: 1})
						return math3d.Vec3{X: h.X / h.W, Y: h.Y / h.W, Z: h.Z / h.W}
					}
					pNear := unproj(0)
					pFar := unproj(1)
					rayDir := pFar.Sub(pNear)
					if denom := rayDir.Dot(n); math.Abs(float64(denom)) > 1e-6 {
						tHit := tc.pos.Sub(pNear).Dot(n) / denom
						samplePos = pNear.Add(rayDir.Scale(tHit))
					}
				}
				wantLin := render3d.ShadeClusteredPoint(samplePos, n, eye.Sub(samplePos), mat, rig, lights)
				want := clusterTestSRGB(wantLin)
				clusterTestAssertPixelNear(t, img, viewW/2, viewH/2, want, 3, tc.name)
			}
		})
	}
}

func TestAreaLightGlossySpecularShapeGolden(t *testing.T) {
	const (
		viewW = 160
		viewH = 120
		near  = float32(0.1)
		far   = float32(40)
	)
	// Glossy dark dielectric floor (roughness 0.2) viewed at a shallow angle so the specular highlight dominates.
	glossyMat := render3d.PBRMaterial{
		BaseColor: math3d.Vec3{X: 0.04, Y: 0.04, Z: 0.05},
		Metallic:  0,
		Roughness: 0.2,
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 1.8, Z: 4.5}, math3d.DegToRad(45), float32(viewW)/viewH, near, far)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: 0.6}, math3d.Vec3Up())
	rig := render3d.LightRig{}

	renderWith := func(lights []render3d.ClusterLight) *image.RGBA {
		sr := gpu.NewSoftwareRenderer(viewW, viewH, gpu.FormatDepth24Plus)
		defer sr.Close()
		dev := sr.Device()
		sys, err := render3d.NewClusteredLightSystem(nil, dev, render3d.DefaultClusterConfig())
		if err != nil {
			t.Fatalf("NewClusteredLightSystem: %v", err)
		}
		defer func() { _ = sys.Close() }()
		floor, err := render3d.UploadMesh(nil, dev, clusterTestFloorMesh(10), render3d.MeshUpload{})
		if err != nil {
			t.Fatalf("UploadMesh: %v", err)
		}
		defer func() { _ = floor.Close() }()
		g := newClusterTestGPU(t, nil, dev, sys)
		g.draw.Write(dev, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), glossyMat))
		clusterTestUpdate(t, sys, dev, cam, viewW, viewH, rig, lights)
		g.cam.WriteCamera(cam)
		return clusterTestRenderSoftware(t, sr, g, sys, floor)
	}

	// Wide 2 x 0.5 area light oriented along X (width=2, height=0.5) emitting downward (-Y).
	areaLight := render3d.NewAreaClusterLight(
		math3d.Vec3{X: 0, Y: 1.8, Z: -0.6},
		math3d.Vec3{Y: -1},
		math3d.Vec3{X: 1},
		math3d.Vec3{X: 1, Y: 0.96, Z: 0.9},
		25, 20, 2.0, 0.5,
	)
	areaImg := renderWith([]render3d.ClusterLight{areaLight})
	assertReference(t, "area_light_specular_shape", areaImg)

	// Point light at the same position for shape comparison.
	pointLight := render3d.NewPointClusterLight(
		math3d.Vec3{X: 0, Y: 1.8, Z: -0.6},
		math3d.Vec3{X: 1, Y: 0.96, Z: 0.9},
		25, 20,
	)
	pointImg := renderWith([]render3d.ClusterLight{pointLight})

	// Measure half-maximum bounding box of the highlight on the floor for both images.
	highlightAspect := func(img *image.RGBA) (spanX, spanY int, aspect float64) {
		var maxLuma uint8
		for y := range viewH {
			for x := range viewW {
				c := img.RGBAAt(x, y)
				if c.R > maxLuma {
					maxLuma = c.R
				}
			}
		}
		thresh := maxLuma / 2
		minX, maxX := viewW, -1
		minY, maxY := viewH, -1
		for y := range viewH {
			for x := range viewW {
				if img.RGBAAt(x, y).R >= thresh {
					if x < minX {
						minX = x
					}
					if x > maxX {
						maxX = x
					}
					if y < minY {
						minY = y
					}
					if y > maxY {
						maxY = y
					}
				}
			}
		}
		if maxX < minX || maxY < minY {
			return 0, 0, 0
		}
		spanX = maxX - minX + 1
		spanY = maxY - minY + 1
		return spanX, spanY, float64(spanX) / float64(spanY)
	}

	areaW, areaH, areaAspect := highlightAspect(areaImg)
	ptW, ptH, ptAspect := highlightAspect(pointImg)
	if areaW == 0 || ptW == 0 {
		t.Fatalf("empty highlight: area=(%dx%d) point=(%dx%d)", areaW, areaH, ptW, ptH)
	}
	if !(areaAspect > ptAspect*1.5) {
		t.Errorf("area light highlight (%dx%d, aspect=%.2f) is not significantly wider than point light (%dx%d, aspect=%.2f)",
			areaW, areaH, areaAspect, ptW, ptH, ptAspect)
	}
}

func TestClusterGridAreaLightRangePlusHalfDiagonalBinning(t *testing.T) {
	cfg := render3d.DefaultClusterConfig()
	grid, err := render3d.NewClusterGrid(cfg)
	if err != nil {
		t.Fatalf("NewClusterGrid: %v", err)
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 10}, math3d.DegToRad(60), 16.0/9.0, 0.5, 50)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	view := cam.ViewMatrix()
	proj := cam.ProjMatrix()

	// Large thin area light (width 12, height 0.2, range 2): half-diagonal is ~6.0008, so bound radius is ~8.0008.
	// Place it centered at X = -2, Z = 0 so its right end (+4, 0, 0) reaches far past its center+range (0, 0, 0) across several screen tiles.
	area := render3d.NewAreaClusterLight(
		math3d.Vec3{X: -2, Y: 0, Z: 0},
		math3d.Vec3{Z: 1},
		math3d.Vec3{X: 1},
		math3d.Vec3One(),
		10, 2.0, 12.0, 0.2,
	)
	pt := render3d.NewPointClusterLight(math3d.Vec3{X: -2, Y: 0, Z: 0}, math3d.Vec3One(), 10, 2.0)

	// Probe world point at X = +4.5, Y = 0, Z = 0: distance from center (-2,0,0) is 6.5 > range(2),
	// but distance from the bar's right end (+4,0,0) is 0.5 < range(2) and 6.5 < range + halfDiag (8.0).
	probe := math3d.Vec3{X: 4.5, Y: 0, Z: 0}
	scr, _, vis := cam.WorldToScreen(probe, 160, 90)
	if !vis {
		t.Fatal("probe point is off-screen")
	}
	tx := int(scr.X / 160 * float32(cfg.TilesX))
	ty := int(scr.Y / 90 * float32(cfg.TilesY))

	grid.AssignLights(view, proj, 0.5, 50, []render3d.ClusterLight{pt})
	sz := grid.SliceForDepth(-view.TransformPoint(probe).Z)
	if got := grid.ClusterLightIndices(tx, ty, sz); len(got) != 0 {
		t.Fatalf("point light with range 2 unexpectedly reached tile (%d,%d,%d) at distance 6.5: %v", tx, ty, sz, got)
	}

	grid.AssignLights(view, proj, 0.5, 50, []render3d.ClusterLight{area})
	if got := grid.ClusterLightIndices(tx, ty, sz); len(got) != 1 {
		t.Fatalf("area light (range 2 + halfDiag 6.0) missing from tile (%d,%d,%d) at distance 6.5: got %v", tx, ty, sz, got)
	}
}

func TestAreaLightFallbackNoGPUCompute(t *testing.T) {
	const (
		viewW = 64
		viewH = 64
		near  = float32(0.1)
		far   = float32(40)
	)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 4, Z: 4}, math3d.DegToRad(50), 1, near, far)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	rig := render3d.LightRig{}
	area := render3d.NewAreaClusterLight(
		math3d.Vec3{X: 0, Y: 2, Z: 0},
		math3d.Vec3{Y: -1},
		math3d.Vec3{X: 1},
		math3d.Vec3{X: 1, Y: 0.9, Z: 0.7},
		20, 15, 2, 1,
	)
	lights := []render3d.ClusterLight{area}

	// Verify ClusteredLightSystem selects fallback when ForceFallback is set and matches CPU reference.
	cfg := render3d.DefaultClusterConfig()
	cfg.ForceFallback = true
	sr := gpu.NewSoftwareRenderer(viewW, viewH, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	sys, err := render3d.NewClusteredLightSystem(nil, dev, cfg)
	if err != nil {
		t.Fatalf("NewClusteredLightSystem: %v", err)
	}
	t.Cleanup(func() { _ = sys.Close() })
	if sys.IsClustered() {
		t.Fatal("expected fallback mode")
	}
	floor, err := render3d.UploadMesh(nil, dev, clusterTestFloorMesh(6), render3d.MeshUpload{})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = floor.Close() })
	g := newClusterTestGPU(t, nil, dev, sys)
	clusterTestUpdate(t, sys, dev, cam, viewW, viewH, rig, lights)
	g.cam.WriteCamera(cam)
	gotImg := clusterTestRenderSoftware(t, sr, g, sys, floor)

	scr, _, vis := cam.WorldToScreen(math3d.Vec3Zero(), viewW, viewH)
	if !vis {
		t.Fatal("origin off-screen")
	}
	px, py := int(scr.X), int(scr.Y)
	exactWorld, ok := clusterTestWorldPointAtPixel(cam, float32(px), float32(py), viewW, viewH)
	if !ok {
		t.Fatal("raycast failed")
	}
	want := clusterTestSRGB(render3d.ShadeClusteredPoint(exactWorld, math3d.Vec3Up(), cam.Pos.Sub(exactWorld), clusterTestMat, rig, lights))
	clusterTestAssertPixelNear(t, gotImg, px, py, want, 3, "fallback-area-center")
}

// TestAreaLightDiskShape checks a disk's area and that ClusterLightFromArea preserves its true
// half-extents and AreaShapeDisk tag for analytical elliptical GPU shading.
func TestAreaLightDiskShape(t *testing.T) {
	if got, want := render3d.AreaShapeDisk.Area(2, 1), float32(math.Pi/2); !(math.Abs(float64(got-want)) <= 1e-6) {
		t.Errorf("disk Area(2, 1) = %v, want %v", got, want)
	}
	if got := render3d.AreaShapeRect.Area(2, 1); got != 2 {
		t.Errorf("rect Area(2, 1) = %v, want 2", got)
	}
	l := render3d.AreaLight{Position: math3d.Vec3{Y: 2}, Direction: math3d.Vec3{Y: -1}, Right: math3d.Vec3{X: 1}, Width: 2, Height: 1, Color: math3d.Vec3One(), Intensity: 20, Range: 5, Shape: render3d.AreaShapeDisk}
	cl, err := render3d.ClusterLightFromArea(l)
	if err != nil {
		t.Fatal(err)
	}
	if cl.Shape != render3d.AreaShapeDisk {
		t.Errorf("disk cluster light shape = %v, want AreaShapeDisk", cl.Shape)
	}
	if !(math.Abs(float64(cl.HalfWidth-1.0)) <= 1e-5) || !(math.Abs(float64(cl.HalfHeight-0.5)) <= 1e-5) {
		t.Errorf("disk cluster light half extents (%v, %v): want (1, 0.5)", cl.HalfWidth, cl.HalfHeight)
	}
	if cl.Intensity != l.Intensity {
		t.Errorf("disk cluster light intensity %v, want %v", cl.Intensity, l.Intensity)
	}
	l.Shape = render3d.AreaShape(4)
	if err := l.Validate(); !errors.Is(err, render3d.ErrInvalidLight) {
		t.Errorf("unknown shape: Validate = %v, want ErrInvalidLight", err)
	}
}
