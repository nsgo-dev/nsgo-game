package render3d_test

import (
	"errors"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func plmBuildQuadLightmapMesh(
	t *testing.T,
	cx *core.Scope,
	dev *gpu.Device,
	label string,
	p0, p1, p2, p3 math3d.Vec3,
	normal math3d.Vec3,
	uvMin, uvMax [2]float32,
) *render3d.GPULightmapMesh {
	t.Helper()
	m := render3d.LightmapMesh{
		Positions: []math3d.Vec3{p0, p1, p2, p3},
		Normals:   []math3d.Vec3{normal, normal, normal, normal},
		UV0: []math3d.Vec2{
			{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}, {X: 0, Y: 1},
		},
		UV1: []math3d.Vec2{
			{X: uvMin[0], Y: uvMin[1]},
			{X: uvMax[0], Y: uvMin[1]},
			{X: uvMax[0], Y: uvMax[1]},
			{X: uvMin[0], Y: uvMax[1]},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
	gm, err := render3d.UploadLightmapMesh(cx, dev, m, render3d.MeshUpload{Label: label})
	if err != nil {
		t.Fatalf("UploadLightmapMesh %s: %v", label, err)
	}
	return gm
}

func plmLuma(c [4]float32) float64 {
	return 0.2126*float64(c[0]) + 0.7152*float64(c[1]) + 0.0722*float64(c[2])
}

func plmRegionLumaVariance(pixels [][4]float32, w, h, x0, y0, x1, y1 uint32) (mean, variance float64) {
	var sum, sumSq, cnt float64
	for y := y0; y < y1 && y < h; y++ {
		for x := x0; x < x1 && x < w; x++ {
			l := plmLuma(pixels[y*w+x])
			sum += l
			sumSq += l * l
			cnt++
		}
	}
	if cnt == 0 {
		return 0, 0
	}
	mean = sum / cnt
	variance = math.Max(0, sumSq/cnt-mean*mean)
	return mean, variance
}

func plmFrameRMSDiff(a, b [][4]float32) float64 {
	var sum float64
	for i := range a {
		dr := float64(a[i][0] - b[i][0])
		dg := float64(a[i][1] - b[i][1])
		db := float64(a[i][2] - b[i][2])
		sum += dr*dr + dg*dg + db*db
	}
	return math.Sqrt(sum / float64(max(len(a), 1)))
}

func TestProgressiveLightMapValidationAndLifecycle(t *testing.T) {
	good := render3d.DefaultProgressiveLightMapOptions()
	if err := good.Validate(); err != nil {
		t.Fatalf("DefaultProgressiveLightMapOptions.Validate: %v", err)
	}
	if err := render3d.DefaultProgressiveLightConfig().Validate(); err != nil {
		t.Fatalf("DefaultProgressiveLightConfig.Validate: %v", err)
	}

	nan := float32(math.NaN())
	badOpts := []struct {
		name string
		mod  func(*render3d.ProgressiveLightMapOptions)
	}{
		{"small resolution", func(o *render3d.ProgressiveLightMapOptions) { o.Resolution = 8 }},
		{"huge resolution", func(o *render3d.ProgressiveLightMapOptions) { o.Resolution = 4096 }},
		{"small shadow res", func(o *render3d.ProgressiveLightMapOptions) { o.ShadowResolution = 8 }},
		{"unsupported format", func(o *render3d.ProgressiveLightMapOptions) { o.Format = gpu.FormatRGBA8Unorm }},
		{"negative max samples", func(o *render3d.ProgressiveLightMapOptions) { o.MaxSamples = -1 }},
		{"spread >= pi/2", func(o *render3d.ProgressiveLightMapOptions) { o.LightSpread = 1.6 }},
		{"nan bounce", func(o *render3d.ProgressiveLightMapOptions) { o.BounceIntensity = nan }},
		{"vpl > 16", func(o *render3d.ProgressiveLightMapOptions) { o.VPLSamples = 17 }},
		{"dilation > 4", func(o *render3d.ProgressiveLightMapOptions) { o.DilationPasses = 5 }},
		{"negative shadow bias", func(o *render3d.ProgressiveLightMapOptions) { o.ShadowBias = -0.1 }},
		{"negative normal bias", func(o *render3d.ProgressiveLightMapOptions) { o.NormalBias = -0.1 }},
	}
	for _, tc := range badOpts {
		o := good
		tc.mod(&o)
		if err := o.Validate(); !errors.Is(err, render3d.ErrInvalidProgressiveLightMap) {
			t.Errorf("%s: got %v, want ErrInvalidProgressiveLightMap", tc.name, err)
		}
	}

	badLight := render3d.DefaultProgressiveLightConfig()
	badLight.LightIntensity = -1
	if err := badLight.Validate(); !errors.Is(err, render3d.ErrInvalidProgressiveLightMap) {
		t.Errorf("negative LightIntensity: got %v, want ErrInvalidProgressiveLightMap", err)
	}

	if _, err := render3d.NewProgressiveLightMap(nil, nil, good); err == nil {
		t.Fatalf("NewProgressiveLightMap(nil dev) succeeded, want error")
	}

	root := testNewRootScope(t)
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	// Disposed scope -> error.
	disposed := testChildScope(root)
	disposed.Dispose()
	smallOpts := render3d.ProgressiveLightMapOptions{Resolution: 32, ShadowResolution: 32}
	if _, err := render3d.NewProgressiveLightMap(disposed, dev, smallOpts); !errors.Is(err, render3d.ErrInvalidProgressiveLightMap) {
		t.Fatalf("disposed scope: got %v, want ErrInvalidProgressiveLightMap", err)
	}

	// Owning scope disposal must invalidate Valid(), Texture(), GPUTexture(), and SetLight().
	liveScope := testChildScope(root)
	scopedPLM, err := render3d.NewProgressiveLightMap(liveScope, dev, smallOpts)
	if err != nil {
		t.Fatalf("NewProgressiveLightMap(liveScope): %v", err)
	}
	// Reject setting both LightmapMesh and Mesh simultaneously.
	lmQuad := plmBuildQuadLightmapMesh(t, root, dev, "both.lm",
		math3d.Vec3{X: -1, Z: -1}, math3d.Vec3{X: 1, Z: -1}, math3d.Vec3{X: 1, Z: 1}, math3d.Vec3{X: -1, Z: 1},
		math3d.Vec3{Y: 1}, [2]float32{0, 0}, [2]float32{1, 1})
	basicQuad, err := render3d.UploadMesh(root, dev, render3d.Mesh{
		Positions: []math3d.Vec3{{X: -1, Z: -1}, {X: 1, Z: -1}, {X: 1, Z: 1}},
		Normals:   []math3d.Vec3{{Y: 1}, {Y: 1}, {Y: 1}},
		UVs:       []math3d.Vec2{{}, {X: 1}, {X: 1, Y: 1}},
	}, render3d.MeshUpload{Label: "both.basic"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	var noopRec ssgiNoopRecorder
	if err := scopedPLM.Step(&noopRec, render3d.ProgressiveLightMapMesh{LightmapMesh: lmQuad, Mesh: basicQuad}); !errors.Is(err, render3d.ErrInvalidProgressiveLightMap) {
		t.Fatalf("Step with both LightmapMesh and Mesh: got %v, want ErrInvalidProgressiveLightMap", err)
	}

	liveScope.Dispose()
	if scopedPLM.Valid() || scopedPLM.Texture() != nil || scopedPLM.GPUTexture() != nil {
		t.Fatalf("ProgressiveLightMap should be invalid with nil Texture/GPUTexture after scope disposal")
	}
	if err := scopedPLM.SetLight(render3d.DefaultProgressiveLightConfig()); !errors.Is(err, render3d.ErrInvalidProgressiveLightMap) {
		t.Fatalf("SetLight on disposed scope: got %v, want ErrInvalidProgressiveLightMap", err)
	}

	// Nil scope succeeds and closes cleanly.
	plm, err := render3d.NewProgressiveLightMap(nil, dev, smallOpts)
	if err != nil {
		t.Fatalf("NewProgressiveLightMap(nil scope): %v", err)
	}
	if !plm.Valid() || plm.Texture() == nil || plm.GPUTexture() == nil {
		t.Fatalf("ProgressiveLightMap should be valid with Texture and GPUTexture")
	}
	if err := plm.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if plm.Valid() || plm.Texture() != nil || plm.GPUTexture() != nil {
		t.Fatalf("ProgressiveLightMap should be invalid after Close")
	}
}

func TestProgressiveLightMapConvergenceSoftShadowsAndStableInitPBRBinding(t *testing.T) {
	root := testNewRootScope(t)
	cx := testChildScope(root)
	defer cx.Dispose()

	sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	floor := plmBuildQuadLightmapMesh(t, cx, dev, "floor",
		math3d.Vec3{X: -2, Y: 0, Z: -2},
		math3d.Vec3{X: 2, Y: 0, Z: -2},
		math3d.Vec3{X: 2, Y: 0, Z: 2},
		math3d.Vec3{X: -2, Y: 0, Z: 2},
		math3d.Vec3{Y: 1},
		[2]float32{0.08, 0.08}, [2]float32{0.92, 0.92},
	)
	occluder, err := render3d.UploadMesh(cx, dev, render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -0.75, Y: 1.1, Z: -0.75},
			{X: 0.75, Y: 1.1, Z: -0.75},
			{X: 0.75, Y: 1.1, Z: 0.75},
			{X: -0.75, Y: 1.1, Z: 0.75},
		},
		Normals: []math3d.Vec3{{Y: 1}, {Y: 1}, {Y: 1}, {Y: 1}},
		UVs:     []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}, {X: 0, Y: 1}},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}, render3d.MeshUpload{Label: "occluder"})
	if err != nil {
		t.Fatalf("UploadMesh occluder: %v", err)
	}

	opts := render3d.DefaultProgressiveLightMapOptions()
	opts.Resolution = 64
	opts.ShadowResolution = 64
	opts.MaxSamples = 24
	opts.LightSpread = 0.4
	opts.DilationPasses = 1
	opts.DisableBounces = true

	plm, err := render3d.NewProgressiveLightMap(cx, dev, opts)
	if err != nil {
		t.Fatalf("NewProgressiveLightMap: %v", err)
	}
	defer func() { _ = plm.Close() }()

	// Bind GPUPBRLightmap BEFORE the very first Step and capture the initial Texture pointer.
	initTex := plm.Texture()
	pbrLM := render3d.DefaultPBRLightmap()
	pbrLM.Lightmap = plm.GPUTexture()
	gpuLM, err := render3d.NewGPUPBRLightmap(cx, dev, pbrLM, render3d.PBRLightmapOptions{Label: "plm.init.pbr"})
	if err != nil {
		t.Fatalf("NewGPUPBRLightmap before first Step: %v", err)
	}
	defer func() { _ = gpuLM.Close() }()

	if err := plm.SetLight(render3d.ProgressiveLightConfig{
		LightDirection: math3d.Vec3{X: 0.0, Y: -1.0, Z: 0.0},
		LightColor:     math3d.Vec3{X: 1.0, Y: 0.98, Z: 0.95},
		LightIntensity: 2.2,
		SkyColor:       math3d.Vec3{X: 0.4, Y: 0.5, Z: 0.7},
		GroundColor:    math3d.Vec3{X: 0.0, Y: 0.0, Z: 0.0},
		SkyIntensity:   0.8,
	}); err != nil {
		t.Fatalf("SetLight: %v", err)
	}

	meshes := []render3d.ProgressiveLightMapMesh{
		{LightmapMesh: floor, Albedo: math3d.Vec3{X: 0.85, Y: 0.85, Z: 0.85}},
		{Mesh: occluder, Albedo: math3d.Vec3{X: 0.2, Y: 0.2, Z: 0.2}},
	}

	var prevPx [][4]float32
	var deltaEarly, deltaMid, deltaLate float64
	var finalPx [][4]float32

	for step := range 24 {
		plm.BeginFrame()
		enc := dev.BeginEncoder()
		if err := plm.Step(enc, meshes...); err != nil {
			t.Fatalf("Step %d: %v", step, err)
		}
		dev.Submit(enc.Finish())

		if plm.Texture() != initTex {
			t.Fatalf("step %d: Texture() handle changed (%p != %p), breaking init-time GPUPBRLightmap binding", step, plm.Texture(), initTex)
		}
		_, _, curPx := ssgiReadRGBA16F(t, dev, initTex)
		if step == 1 {
			deltaEarly = plmFrameRMSDiff(prevPx, curPx)
		} else if step == 8 {
			deltaMid = plmFrameRMSDiff(prevPx, curPx)
		} else if step == 23 {
			deltaLate = plmFrameRMSDiff(prevPx, curPx)
			finalPx = curPx
		}
		prevPx = curPx
	}

	if plm.SampleCount() != 24 || !plm.Converged() || plm.Progress() != 1.0 {
		t.Fatalf("unexpected convergence state: count=%d converged=%v progress=%v", plm.SampleCount(), plm.Converged(), plm.Progress())
	}

	t.Logf("PLM convergence RMS delta: step 1=%.5f -> step 8=%.5f -> step 23=%.5f", deltaEarly, deltaMid, deltaLate)
	if !(deltaEarly > deltaMid && deltaMid > deltaLate) {
		t.Errorf("expected monotonically decreasing frame-to-frame delta, got early=%.5f mid=%.5f late=%.5f", deltaEarly, deltaMid, deltaLate)
	}

	centerLuma, _ := plmRegionLumaVariance(finalPx, 64, 64, 28, 28, 36, 36)
	penumbraLuma, _ := plmRegionLumaVariance(finalPx, 64, 64, 18, 28, 22, 36)
	outerLuma, _ := plmRegionLumaVariance(finalPx, 64, 64, 8, 8, 16, 16)
	t.Logf("PLM floor luma: center=%.4f penumbra=%.4f outer=%.4f", centerLuma, penumbraLuma, outerLuma)

	if !(centerLuma < outerLuma*0.65) {
		t.Errorf("expected shadowed center (%.4f) to be significantly darker than sunlit outer floor (%.4f)", centerLuma, outerLuma)
	}
	if !(penumbraLuma > centerLuma+0.05) || !(penumbraLuma < outerLuma-0.05) {
		t.Errorf("expected smooth soft-shadow penumbra (%.4f) strictly between center (%.4f) and outer (%.4f)", penumbraLuma, centerLuma, outerLuma)
	}

	// Verify 1-pass UV-gutter dilation filled the border texel just outside [0.08, 0.92] on initTex.
	gutterPx := finalPx[32*64+4]
	if !(gutterPx[3] >= 0.5) || !(plmLuma(gutterPx) > 0.1) {
		t.Errorf("expected UV-gutter dilation to populate seam texel (4,32), got RGBA=%v", gutterPx)
	}
	if !gpuLM.Valid() {
		t.Fatalf("GPUPBRLightmap bound before first Step should remain valid")
	}

	// Also verify DilationPasses == 0 keeps Texture()/GPUTexture() stable across odd and even steps!
	noDilOpts := opts
	noDilOpts.Resolution = 32
	noDilOpts.ShadowResolution = 32
	noDilOpts.DilationPasses = 0
	noDilOpts.MaxSamples = 4
	plmNoDil, err := render3d.NewProgressiveLightMap(cx, dev, noDilOpts)
	if err != nil {
		t.Fatalf("NewProgressiveLightMap DilationPasses=0: %v", err)
	}
	defer func() { _ = plmNoDil.Close() }()
	initNoDilTex := plmNoDil.Texture()
	pbrNoDil := render3d.DefaultPBRLightmap()
	pbrNoDil.Lightmap = plmNoDil.GPUTexture()
	gpuLMNoDil, err := render3d.NewGPUPBRLightmap(cx, dev, pbrNoDil, render3d.PBRLightmapOptions{Label: "plm.nodil.pbr"})
	if err != nil {
		t.Fatalf("NewGPUPBRLightmap DilationPasses=0: %v", err)
	}
	defer func() { _ = gpuLMNoDil.Close() }()

	for step := range 3 {
		plmNoDil.BeginFrame()
		enc := dev.BeginEncoder()
		if err := plmNoDil.Step(enc, meshes...); err != nil {
			t.Fatalf("DilationPasses=0 Step %d: %v", step, err)
		}
		dev.Submit(enc.Finish())
		if plmNoDil.Texture() != initNoDilTex {
			t.Fatalf("DilationPasses=0 step %d: Texture() changed handle", step)
		}
	}
	_, _, ndPx := ssgiReadRGBA16F(t, dev, initNoDilTex)
	ndOuter, _ := plmRegionLumaVariance(ndPx, 32, 32, 4, 4, 8, 8)
	if !(ndOuter >= 0.5) {
		t.Errorf("DilationPasses=0 init-bound Texture() was not updated: outerLuma=%.4f", ndOuter)
	}
}

func TestProgressiveLightMapMultiBounceOffsetWorldAndSkyGroundHemisphere(t *testing.T) {
	root := testNewRootScope(t)
	cx := testChildScope(root)
	defer cx.Dispose()

	sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	floor := plmBuildQuadLightmapMesh(t, cx, dev, "floor",
		math3d.Vec3{X: -1.0, Y: 0, Z: -1.5},
		math3d.Vec3{X: 2.0, Y: 0, Z: -1.5},
		math3d.Vec3{X: 2.0, Y: 0, Z: 1.5},
		math3d.Vec3{X: -1.0, Y: 0, Z: 1.5},
		math3d.Vec3{Y: 1},
		[2]float32{0.05, 0.05}, [2]float32{0.45, 0.95},
	)
	redWall := plmBuildQuadLightmapMesh(t, cx, dev, "red_wall",
		math3d.Vec3{X: -1.0, Y: 0, Z: -1.5},
		math3d.Vec3{X: -1.0, Y: 0, Z: 1.5},
		math3d.Vec3{X: -1.0, Y: 2.4, Z: 1.5},
		math3d.Vec3{X: -1.0, Y: 2.4, Z: -1.5},
		math3d.Vec3{X: 1},
		[2]float32{0.55, 0.05}, [2]float32{0.95, 0.95},
	)

	lightCfg := render3d.ProgressiveLightConfig{
		LightDirection: math3d.Vec3{X: -0.7, Y: -0.7, Z: 0.0}.Norm(),
		LightColor:     math3d.Vec3{X: 1, Y: 1, Z: 1},
		LightIntensity: 2.5,
		SkyColor:       math3d.Vec3{X: 0.1, Y: 0.1, Z: 0.1},
		GroundColor:    math3d.Vec3{X: 0.0, Y: 0.0, Z: 0.0},
		SkyIntensity:   0.2,
	}

	runBake := func(disableBounces bool, offset math3d.Vec3) [3]float32 {
		opts := render3d.DefaultProgressiveLightMapOptions()
		opts.Resolution = 48
		opts.ShadowResolution = 48
		opts.MaxSamples = 10
		opts.BounceIntensity = 1.0
		opts.DisableBounces = disableBounces
		opts.VPLSamples = 12
		opts.DilationPasses = 0

		plm, err := render3d.NewProgressiveLightMap(cx, dev, opts)
		if err != nil {
			t.Fatalf("NewProgressiveLightMap: %v", err)
		}
		defer func() { _ = plm.Close() }()
		if err := plm.SetLight(lightCfg); err != nil {
			t.Fatalf("SetLight: %v", err)
		}
		xform := math3d.Translate(offset)
		meshes := []render3d.ProgressiveLightMapMesh{
			{LightmapMesh: floor, Model: xform, Albedo: math3d.Vec3{X: 0.85, Y: 0.85, Z: 0.85}},
			{LightmapMesh: redWall, Model: xform, Albedo: math3d.Vec3{X: 0.98, Y: 0.04, Z: 0.04}},
		}
		for range 10 {
			plm.BeginFrame()
			enc := dev.BeginEncoder()
			if err := plm.Accumulate(enc, meshes...); err != nil {
				t.Fatalf("Accumulate: %v", err)
			}
			dev.Submit(enc.Finish())
		}
		w, h, px := ssgiReadRGBA16F(t, dev, plm.Texture())
		return ssgiRegionMean(px, w, h, 4, 15, 9, 33)
	}

	withBounce := runBake(false, math3d.Vec3{})
	noBounce := runBake(true, math3d.Vec3{})
	// Offset the entire world by (+5000, +5000, +5000) to prove FP16 scene-relative rsmPos precision!
	offsetBounce := runBake(false, math3d.Vec3{X: 5000, Y: 5000, Z: 5000})
	t.Logf("PLM floor near red wall: withBounce=%v offset5000=%v noBounce=%v", withBounce, offsetBounce, noBounce)

	redExcessBounce := withBounce[0] - withBounce[2]
	redExcessOffset := offsetBounce[0] - offsetBounce[2]
	redExcessNoBounce := noBounce[0] - noBounce[2]
	if !(redExcessBounce > redExcessNoBounce+0.08) {
		t.Errorf("expected multi-bounce red color bleed (R-B=%.4f) to exceed no-bounce control (R-B=%.4f)", redExcessBounce, redExcessNoBounce)
	}
	if !(redExcessOffset > redExcessNoBounce+0.08) {
		t.Errorf("expected +5000 offset world multi-bounce red bleed (R-B=%.4f) to match origin precision (R-B=%.4f)", redExcessOffset, redExcessBounce)
	}

	// Emissive-only bounce (zero directional sun).
	emOpts := render3d.DefaultProgressiveLightMapOptions()
	emOpts.Resolution = 48
	emOpts.ShadowResolution = 48
	emOpts.MaxSamples = 8
	emOpts.BounceIntensity = 1.0
	emOpts.VPLSamples = 12
	emOpts.DilationPasses = 0
	emPLM, err := render3d.NewProgressiveLightMap(cx, dev, emOpts)
	if err != nil {
		t.Fatalf("NewProgressiveLightMap emissive: %v", err)
	}
	defer func() { _ = emPLM.Close() }()
	if err := emPLM.SetLight(render3d.ProgressiveLightConfig{}); err != nil {
		t.Fatalf("SetLight zero: %v", err)
	}
	emMeshes := []render3d.ProgressiveLightMapMesh{
		{LightmapMesh: floor, Albedo: math3d.Vec3{X: 0.85, Y: 0.85, Z: 0.85}},
		{LightmapMesh: redWall, Albedo: math3d.Vec3{X: 0.2, Y: 0.2, Z: 0.2}, Emissive: math3d.Vec3{X: 3.5, Y: 0.1, Z: 0.05}},
	}
	for range 8 {
		emPLM.BeginFrame()
		enc := dev.BeginEncoder()
		if err := emPLM.Step(enc, emMeshes...); err != nil {
			t.Fatalf("Step emissive: %v", err)
		}
		dev.Submit(enc.Finish())
	}
	w, h, emPx := ssgiReadRGBA16F(t, dev, emPLM.Texture())
	emFloor := ssgiRegionMean(emPx, w, h, 4, 15, 9, 33)
	t.Logf("PLM floor from emissive red wall: %v", emFloor)
	if !(emFloor[0] >= 0.08) || !(emFloor[0] > emFloor[2]*3.0) {
		t.Errorf("expected warm red bounce from emissive wall, got RGB=%v", emFloor)
	}

	// Sky vs Ground hemisphere separation: upward floor gets pure SkyColor (blue),
	// downward ceiling gets pure GroundColor (warm green/orange), with no cross-pollution!
	upFloor := plmBuildQuadLightmapMesh(t, cx, dev, "sky.floor",
		math3d.Vec3{X: -1, Y: 0, Z: -1}, math3d.Vec3{X: 1, Y: 0, Z: -1},
		math3d.Vec3{X: 1, Y: 0, Z: 1}, math3d.Vec3{X: -1, Y: 0, Z: 1},
		math3d.Vec3{Y: 1}, [2]float32{0.05, 0.05}, [2]float32{0.45, 0.95})
	downCeiling := plmBuildQuadLightmapMesh(t, cx, dev, "sky.ceiling",
		math3d.Vec3{X: -1, Y: 3, Z: -1}, math3d.Vec3{X: 1, Y: 3, Z: -1},
		math3d.Vec3{X: 1, Y: 3, Z: 1}, math3d.Vec3{X: -1, Y: 3, Z: 1},
		math3d.Vec3{Y: -1}, [2]float32{0.55, 0.05}, [2]float32{0.95, 0.95})
	skyOpts := render3d.DefaultProgressiveLightMapOptions()
	skyOpts.Resolution = 32
	skyOpts.ShadowResolution = 32
	skyOpts.DisableBounces = true
	skyOpts.DilationPasses = 0
	skyPLM, err := render3d.NewProgressiveLightMap(cx, dev, skyOpts)
	if err != nil {
		t.Fatalf("NewProgressiveLightMap sky/ground: %v", err)
	}
	defer func() { _ = skyPLM.Close() }()
	if err := skyPLM.SetLight(render3d.ProgressiveLightConfig{
		SkyColor:     math3d.Vec3{X: 0.0, Y: 0.0, Z: 1.0}, // pure blue sky
		GroundColor:  math3d.Vec3{X: 0.0, Y: 1.0, Z: 0.0}, // pure green ground
		SkyIntensity: 1.0,
	}); err != nil {
		t.Fatalf("SetLight sky/ground: %v", err)
	}
	skyMeshes := []render3d.ProgressiveLightMapMesh{
		{LightmapMesh: upFloor, NoCastShadow: true},
		{LightmapMesh: downCeiling, NoCastShadow: true},
	}
	for range 8 {
		skyPLM.BeginFrame()
		enc := dev.BeginEncoder()
		if err := skyPLM.Step(enc, skyMeshes...); err != nil {
			t.Fatalf("Step sky/ground: %v", err)
		}
		dev.Submit(enc.Finish())
	}
	sw, sh, skyPx := ssgiReadRGBA16F(t, dev, skyPLM.Texture())
	floorRGB := ssgiRegionMean(skyPx, sw, sh, 4, 8, 12, 24)
	ceilRGB := ssgiRegionMean(skyPx, sw, sh, 20, 8, 28, 24)
	t.Logf("Sky/Ground separation: floor=%v ceiling=%v", floorRGB, ceilRGB)
	if !(floorRGB[2] >= 0.6) || !(floorRGB[1] <= 0.01) {
		t.Errorf("expected floor to receive pure blue SkyColor with zero GroundColor pollution, got %v", floorRGB)
	}
	if !(ceilRGB[1] >= 0.6) || !(ceilRGB[2] <= 0.01) {
		t.Errorf("expected downward-facing ceiling to receive pure green GroundColor, got %v", ceilRGB)
	}
}

func TestProgressiveLightMapResetMaxSamplesReversedZSameEncoderAndZeroAllocs(t *testing.T) {
	root := testNewRootScope(t)
	cx := testChildScope(root)
	defer cx.Dispose()

	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	floor := plmBuildQuadLightmapMesh(t, cx, dev, "floor",
		math3d.Vec3{X: -2, Y: 0, Z: -2},
		math3d.Vec3{X: 2, Y: 0, Z: -2},
		math3d.Vec3{X: 2, Y: 0, Z: 2},
		math3d.Vec3{X: -2, Y: 0, Z: 2},
		math3d.Vec3{Y: 1},
		[2]float32{0.05, 0.05}, [2]float32{0.95, 0.95},
	)
	occluder, err := render3d.UploadMesh(cx, dev, render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -0.7, Y: 1.0, Z: -0.7},
			{X: 0.7, Y: 1.0, Z: -0.7},
			{X: 0.7, Y: 1.0, Z: 0.7},
			{X: -0.7, Y: 1.0, Z: 0.7},
		},
		Normals: []math3d.Vec3{{Y: 1}, {Y: 1}, {Y: 1}, {Y: 1}},
		UVs:     []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}, {X: 0, Y: 1}},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}, render3d.MeshUpload{Label: "occ"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}

	opts := render3d.DefaultProgressiveLightMapOptions()
	opts.Resolution = 32
	opts.ShadowResolution = 32
	opts.MaxSamples = 4
	opts.ReversedZ = true
	opts.DilationPasses = 1

	plm, err := render3d.NewProgressiveLightMap(cx, dev, opts)
	if err != nil {
		t.Fatalf("NewProgressiveLightMap reversed-Z: %v", err)
	}
	defer func() { _ = plm.Close() }()

	if err := plm.SetLight(render3d.ProgressiveLightConfig{
		LightDirection: math3d.Vec3{Y: -1},
		LightColor:     math3d.Vec3{X: 1, Y: 1, Z: 1},
		LightIntensity: 2.0,
		SkyColor:       math3d.Vec3{X: 0.3, Y: 0.3, Z: 0.3},
		SkyIntensity:   0.5,
	}); err != nil {
		t.Fatalf("SetLight: %v", err)
	}

	meshes := []render3d.ProgressiveLightMapMesh{
		{LightmapMesh: floor},
		{Mesh: occluder},
	}

	// Run 6 Steps inside a SINGLE encoder without BeginFrame in between.
	enc := dev.BeginEncoder()
	for range 6 {
		if err := plm.Step(enc, meshes...); err != nil {
			t.Fatalf("same-encoder Step: %v", err)
		}
	}
	dev.Submit(enc.Finish())

	if plm.SampleCount() != 4 || !plm.Converged() || plm.Progress() != 1.0 {
		t.Fatalf("after 6 steps with MaxSamples=4: count=%d converged=%v progress=%v", plm.SampleCount(), plm.Converged(), plm.Progress())
	}

	// Converged Step must be a strictly 0-allocation no-op.
	var noopRec ssgiNoopRecorder
	convAllocs := testing.AllocsPerRun(35, func() {
		plm.BeginFrame()
		if err := plm.Step(&noopRec, meshes...); err != nil {
			t.Fatalf("converged Step: %v", err)
		}
	})
	if !(convAllocs <= 0) {
		t.Errorf("converged ProgressiveLightMap.Step allocated %.1f allocs/frame, want 0", convAllocs)
	}

	_, _, revPx := ssgiReadRGBA16F(t, dev, plm.Texture())
	centerLuma, _ := plmRegionLumaVariance(revPx, 32, 32, 13, 13, 19, 19)
	outerLuma, _ := plmRegionLumaVariance(revPx, 32, 32, 3, 3, 8, 8)
	if !(centerLuma < outerLuma*0.75) {
		t.Errorf("reversed-Z shadow failed: centerLuma=%.4f outerLuma=%.4f", centerLuma, outerLuma)
	}

	// Automatic invalidation when geometry transform changes.
	meshes[1].Model = math3d.Translate(math3d.Vec3{X: 1.2, Y: 0, Z: 0})
	plm.BeginFrame()
	enc = dev.BeginEncoder()
	if err := plm.Step(enc, meshes...); err != nil {
		t.Fatalf("Step after move: %v", err)
	}
	dev.Submit(enc.Finish())
	if plm.SampleCount() != 1 || plm.Converged() {
		t.Fatalf("expected geometry move to auto-reset to SampleCount=1, got %d", plm.SampleCount())
	}

	// Explicit Reset().
	plm.Reset()
	if plm.SampleCount() != 0 || plm.Progress() != 0 {
		t.Fatalf("expected Reset() to zero SampleCount and Progress, got %d, %v", plm.SampleCount(), plm.Progress())
	}

	// Steady-state 35-frame allocation & zero-GPU-churn check past 128 uniform slots!
	optsNoCap := opts
	optsNoCap.MaxSamples = 0
	plmAlloc, err := render3d.NewProgressiveLightMap(cx, dev, optsNoCap)
	if err != nil {
		t.Fatalf("NewProgressiveLightMap alloc: %v", err)
	}
	defer func() { _ = plmAlloc.Close() }()

	probeBuf, err := dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: "plm.alloc.probe",
		Size:  512,
		Usage: gpu.UsageUniform | gpu.UsageCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateBuffer probe: %v", err)
	}
	var probeBytes [512]byte
	wbAllocs := testing.AllocsPerRun(10, func() {
		dev.WriteBuffer(probeBuf, 0, probeBytes[:])
	})

	plmAlloc.BeginFrame()
	if err := plmAlloc.Step(&noopRec, meshes...); err != nil {
		t.Fatalf("warmup Step: %v", err)
	}
	summaryBefore := render3d.ResourceSummary()
	allocs := testing.AllocsPerRun(35, func() {
		plmAlloc.BeginFrame()
		if err := plmAlloc.Step(&noopRec, meshes...); err != nil {
			t.Fatalf("alloc Step: %v", err)
		}
	})
	summaryAfter := render3d.ResourceSummary()
	if summaryAfter != summaryBefore {
		t.Errorf("steady-state 35-frame loop churned GPU resources: before=%+v after=%+v", summaryBefore, summaryAfter)
	}
	// Step batches all caster/receiver/dilation uniforms into 1 WriteBuffer call.
	if !(allocs <= wbAllocs) {
		t.Errorf("steady-state ProgressiveLightMap.Step allocated %.1f allocs/frame (Device.WriteBuffer baseline=%.1f), want <= %.1f", allocs, wbAllocs, wbAllocs)
	}
}

func TestProgressiveLightMapResourceAccountingAndScopeDisposal(t *testing.T) {
	root := testNewRootScope(t)
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	base := render3d.ResourceSummary()
	opts := render3d.ProgressiveLightMapOptions{
		Resolution:       64,
		ShadowResolution: 64,
		DilationPasses:   1,
	}

	// 1. Explicit Close() path checking Texture, Buffer, AND Pipeline counts/bytes.
	cx1 := testChildScope(root)
	plm, err := render3d.NewProgressiveLightMap(cx1, dev, opts)
	if err != nil {
		t.Fatalf("NewProgressiveLightMap: %v", err)
	}
	live := render3d.ResourceSummary()
	if live.TextureCount <= base.TextureCount || live.BufferCount <= base.BufferCount || live.PipelineCount <= base.PipelineCount {
		t.Fatalf("expected tracked textures, buffers, and pipelines while live: base=%+v live=%+v", base, live)
	}
	if err := plm.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if after := render3d.ResourceSummary(); after != base {
		t.Errorf("resource leak after Close: got %+v, want baseline %+v", after, base)
	}
	cx1.Dispose()

	// 2. Scope disposal path without calling Close().
	cx2 := testChildScope(root)
	_, err = render3d.NewProgressiveLightMap(cx2, dev, opts)
	if err != nil {
		t.Fatalf("NewProgressiveLightMap scope disposal: %v", err)
	}
	cx2.Dispose()
	if disp := render3d.ResourceSummary(); disp != base {
		t.Errorf("resource leak after scope disposal: got %+v, want baseline %+v", disp, base)
	}
}

func TestProgressiveLightMapEffectRerunScopeIsolation(t *testing.T) {
	root := testNewRootScope(t)
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	outer := testChildScope(root)
	defer outer.Dispose()
	floor := plmBuildQuadLightmapMesh(t, outer, dev, "eff.floor",
		math3d.Vec3{X: -1, Y: 0, Z: -1}, math3d.Vec3{X: 1, Y: 0, Z: -1},
		math3d.Vec3{X: 1, Y: 0, Z: 1}, math3d.Vec3{X: -1, Y: 0, Z: 1},
		math3d.Vec3{Y: 1}, [2]float32{0.05, 0.05}, [2]float32{0.95, 0.95})

	base := render3d.ResourceSummary()
	plm, err := render3d.NewProgressiveLightMap(outer, dev, render3d.ProgressiveLightMapOptions{
		Resolution:       32,
		ShadowResolution: 32,
		DilationPasses:   1,
	})
	if err != nil {
		t.Fatalf("NewProgressiveLightMap: %v", err)
	}

	tick := core.NewSignal(root, 0)
	runs := 0
	stop := root.Effect(func() {
		v := tick.Get()
		runs++
		if v == 0 {
			return
		}
		plm.BeginFrame()
		enc := dev.BeginEncoder()
		if serr := plm.Step(enc, render3d.ProgressiveLightMapMesh{LightmapMesh: floor}); serr != nil {
			t.Errorf("Step inside Effect tick %d: %v", v, serr)
		}
		dev.Submit(enc.Finish())
	})

	tick.Set(1)
	tick.Set(2)
	tick.Set(0) // Disposes tick 2's Effect scope without destroying plm.
	stop()

	if runs < 4 {
		t.Fatalf("expected >= 4 effect runs, got %d", runs)
	}
	if !plm.Valid() || plm.Texture() == nil || plm.SampleCount() != 2 {
		t.Fatalf("ProgressiveLightMap damaged by Effect re-run: valid=%v samples=%d", plm.Valid(), plm.SampleCount())
	}
	plm.BeginFrame()
	if err := plm.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := render3d.ResourceSummary(); got != base {
		t.Errorf("resource leak after Effect re-runs + Close: got %+v, want %+v", got, base)
	}
}
