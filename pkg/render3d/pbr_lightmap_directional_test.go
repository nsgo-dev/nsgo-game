package render3d_test

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func encodeDirTexel(dir math3d.Vec3, coherence float32) color.NRGBA {
	d := dir.Norm()
	toByte := func(v float32) uint8 {
		v = math3d.Clamp(v, 0, 1)
		return uint8(math.Round(float64(v) * 255))
	}
	return color.NRGBA{
		R: toByte(d.X*0.5 + 0.5),
		G: toByte(d.Y*0.5 + 0.5),
		B: toByte(d.Z*0.5 + 0.5),
		A: toByte(coherence),
	}
}

func TestPBRLightmapWGSLBudgetAndPortability(t *testing.T) {
	const maxWGSLBytes = 65536
	variants := []struct {
		name string
		src  string
	}{
		{"PBRLightmapWGSL", render3d.PBRLightmapWGSL()},
		{"PBRLightmapLinearWGSL", render3d.PBRLightmapLinearWGSL()},
		{"PBRLightmapColoredWGSL", render3d.PBRLightmapColoredWGSL()},
		{"PBRLightmapColoredLinearWGSL", render3d.PBRLightmapColoredLinearWGSL()},
	}
	for _, v := range variants {
		if len(v.src) >= maxWGSLBytes {
			t.Errorf("%s length = %d bytes, want < %d", v.name, len(v.src), maxWGSLBytes)
		}
		if _, err := gpu.CompileWGSL(v.src); err != nil {
			t.Errorf("CompileWGSL(%s): %v", v.name, err)
		}
	}
}

func TestPBRLightmapDirectionalBumpReliefAndCPUParity(t *testing.T) {
	const size = 48
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	cx := core.NewRoot(core.RootOptions{})
	t.Cleanup(cx.Dispose)

	cam := pbrLightmapOrthoCamera(1)
	camBuf, err := render3d.NewCameraBuffer(cx, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	camBuf.WriteCamera(cam)
	lightBuf, err := render3d.NewLightBuffer(cx, dev, render3d.LightRig{}, render3d.LightBufferOptions{Label: "dir-lm.lights"})
	if err != nil {
		t.Fatalf("NewLightBuffer: %v", err)
	}
	matDefs, err := render3d.NewMaterialDefaults(cx, dev, render3d.MaterialDefaultsOptions{Label: "dir-lm.matdefs"})
	if err != nil {
		t.Fatalf("NewMaterialDefaults: %v", err)
	}
	lmLayout, err := render3d.PBRLightmapBindGroupLayout(cx, dev)
	if err != nil {
		t.Fatalf("PBRLightmapBindGroupLayout: %v", err)
	}
	pipe, err := render3d.NewPBRLightmapPipeline(cx, dev, camBuf.Layout(), lightBuf.Layout(), matDefs.Layout(), lmLayout, render3d.PBRLightmapPipelineOptions{
		Label:       "dir-lm.pipe",
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewPBRLightmapPipeline: %v", err)
	}
	quadMesh, err := render3d.UploadLightmapMesh(cx, dev, pbrLightmapQuad(-1, -1, 1, 1), render3d.MeshUpload{Label: "dir-lm.quad"})
	if err != nil {
		t.Fatalf("UploadLightmapMesh: %v", err)
	}

	// Uniform mid-gray baked irradiance so any difference between left and right halves comes strictly from directional modulation.
	irrTex, err := render3d.UploadTexture(cx, dev, pbrLightmapSolidImage(4, 4, color.NRGBA{R: 128, G: 128, B: 128, A: 255}), render3d.TextureUpload{
		Label: "dir-lm.irr",
	})
	if err != nil {
		t.Fatalf("UploadTexture(irr): %v", err)
	}
	// Dominant light arrives from (+X, 0, +Z) normalized with full coherence (1.0).
	domDir := math3d.Vec3{X: 0.70710677, Y: 0, Z: 0.70710677}
	dirTex, err := render3d.UploadTexture(cx, dev, pbrLightmapSolidImage(4, 4, encodeDirTexel(domDir, 1.0)), render3d.TextureUpload{
		Label: "dir-lm.dir",
	})
	if err != nil {
		t.Fatalf("UploadTexture(dir): %v", err)
	}

	// Build a tangent-space normal map whose left half tilts toward +X (lit slope) and right half tilts toward -X (opposing slope).
	normImg := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			if x < 2 {
				normImg.SetNRGBA(x, y, color.NRGBA{R: 235, G: 128, B: 165, A: 255}) // tilted +X
			} else {
				normImg.SetNRGBA(x, y, color.NRGBA{R: 20, G: 128, B: 165, A: 255}) // tilted -X
			}
		}
	}
	normTex, err := render3d.UploadTexture(cx, dev, normImg, render3d.TextureUpload{Label: "dir-lm.norm"})
	if err != nil {
		t.Fatalf("UploadTexture(norm): %v", err)
	}
	nearestSamp, err := render3d.NewGPUSampler(cx, dev, render3d.SamplerNearestClamp())
	if err != nil {
		t.Fatalf("NewGPUSampler: %v", err)
	}

	matCfg := render3d.DefaultMaterial()
	matCfg.BaseColorFactor = [4]float32{0.8, 0.8, 0.8, 1}
	matCfg.MetallicFactor = 0.0
	matCfg.RoughnessFactor = 0.85
	matCfg.NormalTexture = normTex
	matCfg.NormalSampler = nearestSamp
	matCfg.NormalScale = 1.0
	gpuMat, err := render3d.NewGPUMaterial(cx, dev, matDefs, matCfg, render3d.MaterialUpload{Label: "dir-lm.mat"})
	if err != nil {
		t.Fatalf("NewGPUMaterial: %v", err)
	}

	renderWith := func(dir *render3d.GPUTexture, disableSpec bool) *image.RGBA {
		cfg := render3d.DefaultPBRLightmap()
		cfg.Lightmap = irrTex
		cfg.DirectionalLightmap = dir
		cfg.DisableDirectionalSpecular = disableSpec
		gpuLM, err := render3d.NewGPUPBRLightmap(cx, dev, cfg, render3d.PBRLightmapOptions{
			Label:        "dir-lm.bind",
			SharedLayout: lmLayout,
		})
		if err != nil {
			t.Fatalf("NewGPUPBRLightmap: %v", err)
		}
		defer func() { _ = gpuLM.Close() }()
		return pbrLightmapRunPass(t, sr, func(pass *gpu.RenderPass) {
			pass.SetPipeline(pipe)
			pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			lightBuf.Bind(pass)
			pass.SetBindGroup(render3d.PBRLightmapMaterialGroup, gpuMat.BindGroup())
			gpuLM.Bind(pass)
			quadMesh.Draw(pass)
		})
	}

	// Without directional lightmap: left and right slopes must render identically flat.
	flatImg := renderWith(nil, true)
	flatLeft := flatImg.RGBAAt(size/4, size/2)
	flatRight := flatImg.RGBAAt(3*size/4, size/2)
	pbrLightmapAssertPixelNear(t, "flat left vs right", flatLeft, flatRight, 1)

	// With directional lightmap: lit slope (+X normal facing +X dominant direction) must be clearly brighter than opposing slope (-X normal).
	dirImg := renderWith(dirTex, true)
	litSlope := dirImg.RGBAAt(size/4, size/2)
	oppSlope := dirImg.RGBAAt(3*size/4, size/2)
	if int(litSlope.R)-int(oppSlope.R) < 35 {
		t.Fatalf("expected crisp directional bump relief: litSlope=%v oppSlope=%v (flat=%v)", litSlope, oppSlope, flatLeft)
	}

	// Verify CPU reference parity on flat normal (energy conservation: dir_mod == 1.0 when n == geom_n).
	cpuFlatMat := render3d.DefaultMaterial()
	cpuFlatMat.MetallicFactor = 0.0
	cpuFlat := render3d.EvaluatePBRLightmap(render3d.PBRLightmapEvalInput{
		Material:                   cpuFlatMat,
		HasLightmap:                true,
		LightmapSample:             [4]float32{0.5, 0.5, 0.5, 1},
		Encoding:                   render3d.LightmapLinear,
		Intensity:                  1,
		HasDirectionalLightmap:     true,
		DirectionalSample:          [4]float32{domDir.X*0.5 + 0.5, domDir.Y*0.5 + 0.5, domDir.Z*0.5 + 0.5, 1},
		DisableDirectionalSpecular: true,
		Normal:                     math3d.Vec3{Z: 1},
		ViewDir:                    math3d.Vec3{Z: 1},
		FrontFacing:                true,
	})
	cpuNoDir := render3d.EvaluatePBRLightmap(render3d.PBRLightmapEvalInput{
		Material:    cpuFlatMat,
		HasLightmap: true,
		LightmapSample: [4]float32{0.5, 0.5, 0.5, 1},
		Encoding:    render3d.LightmapLinear,
		Intensity:   1,
		Normal:      math3d.Vec3{Z: 1},
		ViewDir:     math3d.Vec3{Z: 1},
		FrontFacing: true,
	})
	if cpuFlat.Indirect.X <= 0.1 || math.Abs(float64(cpuFlat.Indirect.X-cpuNoDir.Indirect.X)) > 1e-4 {
		t.Errorf("flat surface directional modulation must conserve energy: withDir=%v withoutDir=%v", cpuFlat.Indirect, cpuNoDir.Indirect)
	}

	// With directional GGX specular enabled on a smooth surface, rendered brightness increases on the specular lobe.
	smoothMatCfg := render3d.DefaultMaterial()
	smoothMatCfg.BaseColorFactor = [4]float32{0.5, 0.5, 0.5, 1}
	smoothMatCfg.MetallicFactor = 0.0
	smoothMatCfg.RoughnessFactor = 0.2
	smoothMat, err := render3d.NewGPUMaterial(cx, dev, matDefs, smoothMatCfg, render3d.MaterialUpload{Label: "dir-lm.smooth"})
	if err != nil {
		t.Fatalf("NewGPUMaterial(smooth): %v", err)
	}
	specDir := math3d.Vec3{X: 0, Y: 0, Z: 1} // aligned with N and V for peak GGX highlight
	specDirTex, err := render3d.UploadTexture(cx, dev, pbrLightmapSolidImage(4, 4, encodeDirTexel(specDir, 1.0)), render3d.TextureUpload{
		Label: "dir-lm.specdir",
	})
	if err != nil {
		t.Fatalf("UploadTexture(specDir): %v", err)
	}
	renderSmooth := func(disableSpec bool) color.RGBA {
		cfg := render3d.DefaultPBRLightmap()
		cfg.Lightmap = irrTex
		cfg.DirectionalLightmap = specDirTex
		cfg.DisableDirectionalSpecular = disableSpec
		gpuLM, err := render3d.NewGPUPBRLightmap(cx, dev, cfg, render3d.PBRLightmapOptions{
			Label:        "dir-lm.spec",
			SharedLayout: lmLayout,
		})
		if err != nil {
			t.Fatalf("NewGPUPBRLightmap: %v", err)
		}
		defer func() { _ = gpuLM.Close() }()
		img := pbrLightmapRunPass(t, sr, func(pass *gpu.RenderPass) {
			pass.SetPipeline(pipe)
			pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			lightBuf.Bind(pass)
			pass.SetBindGroup(render3d.PBRLightmapMaterialGroup, smoothMat.BindGroup())
			gpuLM.Bind(pass)
			quadMesh.Draw(pass)
		})
		return img.RGBAAt(size/2, size/2)
	}
	noSpecPx := renderSmooth(true)
	withSpecPx := renderSmooth(false)
	if withSpecPx.R <= noSpecPx.R+5 {
		t.Errorf("expected directional GGX specular lobe to brighten smooth surface: withSpec=%v noSpec=%v", withSpecPx, noSpecPx)
	}
}

func TestPBRLightmapShadowmaskModulationAndReversedZSRGB(t *testing.T) {
	const size = 32
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	cx := core.NewRoot(core.RootOptions{})
	t.Cleanup(cx.Dispose)

	cam := pbrLightmapOrthoCamera(1)
	camBuf, err := render3d.NewCameraBuffer(cx, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	camBuf.WriteCamera(cam)
	rig := render3d.LightRig{
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{Z: -1},
			Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity: 2.5,
		}},
	}
	lightBuf, err := render3d.NewLightBuffer(cx, dev, rig, render3d.LightBufferOptions{Label: "sm.lights"})
	if err != nil {
		t.Fatalf("NewLightBuffer: %v", err)
	}
	matDefs, err := render3d.NewMaterialDefaults(cx, dev, render3d.MaterialDefaultsOptions{Label: "sm.matdefs"})
	if err != nil {
		t.Fatalf("NewMaterialDefaults: %v", err)
	}
	lmLayout, err := render3d.PBRLightmapBindGroupLayout(cx, dev)
	if err != nil {
		t.Fatalf("PBRLightmapBindGroupLayout: %v", err)
	}
	pipe, err := render3d.NewPBRLightmapPipeline(cx, dev, camBuf.Layout(), lightBuf.Layout(), matDefs.Layout(), lmLayout, render3d.PBRLightmapPipelineOptions{
		Label:       "sm.pipe",
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewPBRLightmapPipeline: %v", err)
	}
	// Also verify Reversed-Z and sRGB color target pipeline compilation cleanly.
	if _, err := render3d.NewPBRLightmapPipeline(cx, dev, camBuf.Layout(), lightBuf.Layout(), matDefs.Layout(), lmLayout, render3d.PBRLightmapPipelineOptions{
		Label:       "sm.pipe.revz.srgb",
		ColorFormat: gpu.FormatRGBA8UnormSRGB,
		DepthFormat: gpu.FormatDepth24Plus,
		ReversedZ:   true,
		Retained:    true,
	}); err != nil {
		t.Fatalf("NewPBRLightmapPipeline(ReversedZ+SRGB): %v", err)
	}

	quadMesh, err := render3d.UploadLightmapMesh(cx, dev, pbrLightmapQuad(-1, -1, 1, 1), render3d.MeshUpload{Label: "sm.quad"})
	if err != nil {
		t.Fatalf("UploadLightmapMesh: %v", err)
	}
	gpuMat, err := render3d.NewGPUMaterial(cx, dev, matDefs, render3d.DefaultMaterial(), render3d.MaterialUpload{Label: "sm.mat"})
	if err != nil {
		t.Fatalf("NewGPUMaterial: %v", err)
	}

	// Dark baked indirect bounce (0.1) so direct light dominates unoccluded areas.
	irrTex, err := render3d.UploadTexture(cx, dev, pbrLightmapSolidImage(4, 4, color.NRGBA{R: 26, G: 26, B: 26, A: 255}), render3d.TextureUpload{Label: "sm.irr"})
	if err != nil {
		t.Fatalf("UploadTexture(irr): %v", err)
	}
	// Shadowmask: left half occluded (R=0), right half lit (R=255).
	smImg := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			r := uint8(0)
			if x >= 2 {
				r = 255
			}
			smImg.SetNRGBA(x, y, color.NRGBA{R: r, G: 255, B: 255, A: 255})
		}
	}
	smTex, err := render3d.UploadTexture(cx, dev, smImg, render3d.TextureUpload{Label: "sm.mask"})
	if err != nil {
		t.Fatalf("UploadTexture(sm): %v", err)
	}
	nearestSamp, err := render3d.NewGPUSampler(cx, dev, render3d.SamplerNearestClamp())
	if err != nil {
		t.Fatalf("NewGPUSampler: %v", err)
	}

	cfg := render3d.DefaultPBRLightmap()
	cfg.Lightmap = irrTex
	cfg.LightmapSampler = nearestSamp
	cfg.Shadowmask = smTex
	cfg.ShadowmaskChannels[0] = render3d.ShadowmaskChannel{Kind: render3d.ShadowmaskDirectional, Index: 0}
	gpuLM, err := render3d.NewGPUPBRLightmap(cx, dev, cfg, render3d.PBRLightmapOptions{
		Label:        "sm.bind",
		SharedLayout: lmLayout,
		Retained:     true,
	})
	if err != nil {
		t.Fatalf("NewGPUPBRLightmap: %v", err)
	}
	img := pbrLightmapRunPass(t, sr, func(pass *gpu.RenderPass) {
		pass.SetPipeline(pipe)
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		lightBuf.Bind(pass)
		pass.SetBindGroup(render3d.PBRLightmapMaterialGroup, gpuMat.BindGroup())
		gpuLM.Bind(pass)
		quadMesh.Draw(pass)
	})
	occluded := img.RGBAAt(size/4, size/2)
	lit := img.RGBAAt(3*size/4, size/2)
	if int(lit.R)-int(occluded.R) < 80 {
		t.Fatalf("expected shadowmask to occlude left half and light right half: occluded=%v lit=%v", occluded, lit)
	}

	// Verify validation rejects sRGB directional/shadowmask textures and disposed scopes.
	srgbTex, err := render3d.UploadTexture(cx, dev, pbrLightmapSolidImage(2, 2, color.NRGBA{R: 128, G: 255, B: 128, A: 255}), render3d.TextureUpload{
		Label: "sm.srgb_bad",
		SRGB:  true,
	})
	if err != nil {
		t.Fatalf("UploadTexture(srgb): %v", err)
	}
	badDir := render3d.DefaultPBRLightmap()
	badDir.DirectionalLightmap = srgbTex
	if err := badDir.Validate(); !errors.Is(err, render3d.ErrInvalidLightmap) {
		t.Errorf("expected ErrInvalidLightmap for sRGB DirectionalLightmap, got %v", err)
	}
	badSM := render3d.DefaultPBRLightmap()
	badSM.Shadowmask = srgbTex
	if err := badSM.Validate(); !errors.Is(err, render3d.ErrInvalidLightmap) {
		t.Errorf("expected ErrInvalidLightmap for sRGB Shadowmask, got %v", err)
	}
	disposed := core.NewRoot(core.RootOptions{})
	disposed.Dispose()
	if _, err := render3d.NewGPUPBRLightmap(disposed, dev, render3d.DefaultPBRLightmap(), render3d.PBRLightmapOptions{}); !errors.Is(err, render3d.ErrInvalidLightmap) {
		t.Errorf("expected ErrInvalidLightmap on disposed scope, got %v", err)
	}
}

func TestLightmapSidecarShadowmaskRoundTripAndValidation(t *testing.T) {
	doc := &render3d.LightmapSidecarDoc{
		Version:     render3d.LightmapSidecarVersion,
		SceneHash:   "sha256:0123456789abcdef",
		Directional: true,
		Atlases: []render3d.LightmapAtlasDoc{{
			ID:               "atlas0",
			Path:             "scenes/level.lightmap_0.png",
			DirectionalPath:  "scenes/level.lightmap_0_dir.png",
			ShadowmaskPath:   "scenes/level.lightmap_0_shadowmask.png",
			ShadowmaskLights: []string{"sun", "torch_a"},
			Width:            256,
			Height:           256,
			Encoding:         "rgbm",
			RGBMMaxRange:     8,
		}},
		Objects: []render3d.LightmapObjectDoc{{
			Object:    "floor",
			Atlas:     "atlas0",
			Scale:     render3d.LightmapVec2{1, 1},
			Offset:    render3d.LightmapVec2{0, 0},
			Intensity: 1,
			UV2:       render3d.LightmapUV2Doc{Source: render3d.LightmapUV2TexCoord1},
		}},
	}
	raw1, err := render3d.EncodeLightmapSidecar(doc)
	if err != nil {
		t.Fatalf("EncodeLightmapSidecar: %v", err)
	}
	parsed, err := render3d.ParseLightmapSidecar(raw1)
	if err != nil {
		t.Fatalf("ParseLightmapSidecar: %v", err)
	}
	raw2, err := render3d.EncodeLightmapSidecar(parsed)
	if err != nil {
		t.Fatalf("EncodeLightmapSidecar round-trip: %v", err)
	}
	if !bytes.Equal(raw1, raw2) {
		t.Fatalf("sidecar YAML round-trip mismatch:\n--- 1 ---\n%s\n--- 2 ---\n%s", raw1, raw2)
	}
	if parsed.Atlases[0].ShadowmaskPath != doc.Atlases[0].ShadowmaskPath || len(parsed.Atlases[0].ShadowmaskLights) != 2 {
		t.Fatalf("parsed shadowmask fields = %+v", parsed.Atlases[0])
	}

	badCases := []string{
		// shadowmaskLights without shadowmaskPath
		"version: 1\nsceneHash: abc\natlases:\n  - id: a0\n    path: a.png\n    shadowmaskLights: [sun]\n    width: 16\n    height: 16\n    encoding: rgbm\nobjects: []\n",
		// > 4 shadowmaskLights
		"version: 1\nsceneHash: abc\natlases:\n  - id: a0\n    path: a.png\n    shadowmaskPath: a_sm.png\n    shadowmaskLights: [l0, l1, l2, l3, l4]\n    width: 16\n    height: 16\n    encoding: rgbm\nobjects: []\n",
		// duplicate shadowmask light ID
		"version: 1\nsceneHash: abc\natlases:\n  - id: a0\n    path: a.png\n    shadowmaskPath: a_sm.png\n    shadowmaskLights: [sun, sun]\n    width: 16\n    height: 16\n    encoding: rgbm\nobjects: []\n",
		// invalid shadowmaskPath with backslash
		"version: 1\nsceneHash: abc\natlases:\n  - id: a0\n    path: a.png\n    shadowmaskPath: 'a\\sm.png'\n    width: 16\n    height: 16\n    encoding: rgbm\nobjects: []\n",
	}
	for i, src := range badCases {
		if _, err := render3d.ParseLightmapSidecar([]byte(src)); !errors.Is(err, render3d.ErrInvalidLightmap) {
			t.Errorf("bad case %d err = %v, want ErrInvalidLightmap", i, err)
		}
	}
}

func TestGPUPBRLightmapNilGuardsLostDeviceAndChannelValidation(t *testing.T) {
	// Nil receiver guards on *GPUPBRLightmap must never panic.
	var nilLM *render3d.GPUPBRLightmap
	nilLM.Bind(nil)
	nilLM.BindAt(nil, render3d.PBRLightmapGroup)
	if nilLM.BindGroup() != nil || nilLM.Layout() != nil || nilLM.UniformBuffer() != nil ||
		nilLM.DirectionalTexture() != nil || nilLM.ShadowmaskTexture() != nil ||
		nilLM.LightmapTexture() != nil || nilLM.LightmapSampler() != nil ||
		nilLM.ByteSize() != 0 || nilLM.Valid() {
		t.Fatal("nil *GPUPBRLightmap returned non-zero state")
	}
	if cfg := nilLM.Config(); cfg != (render3d.PBRLightmap{}) {
		t.Fatalf("nil Config() = %+v, want zero", cfg)
	}
	if err := nilLM.Close(); err != nil {
		t.Errorf("nil Close() = %v, want nil", err)
	}
	if err := nilLM.SetModel(nil, math3d.Mat4Identity()); !errors.Is(err, render3d.ErrInvalidLightmap) {
		t.Errorf("nil SetModel err = %v, want ErrInvalidLightmap", err)
	}
	if err := nilLM.Update(nil, render3d.DefaultPBRLightmap()); !errors.Is(err, render3d.ErrInvalidLightmap) {
		t.Errorf("nil Update err = %v, want ErrInvalidLightmap", err)
	}

	// Nil device errors.
	if _, err := render3d.PBRLightmapBindGroupLayout(nil, nil); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Errorf("PBRLightmapBindGroupLayout(nil dev) = %v, want ErrDeviceLost", err)
	}
	if _, err := render3d.NewGPUPBRLightmap(nil, nil, render3d.DefaultPBRLightmap(), render3d.PBRLightmapOptions{}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Errorf("NewGPUPBRLightmap(nil dev) = %v, want ErrDeviceLost", err)
	}

	// Lost device errors via simulated GPU context loss.
	var (
		capturedScope *core.Scope
		capturedDev   *gpu.Device
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		capturedScope = cx
		return gpu.View(cx, gpu.ViewProps{
			TestID:      "pbr-lm-lost-view",
			Style:       core.Style{Width: core.Pt(8), Height: core.Pt(8)},
			DepthFormat: gpu.FormatDepth24Plus,
			OnReady: func(dev *gpu.Device) {
				capturedDev = dev
			},
			OnFrame: func(*gpu.Frame) {},
		})
	}, nsgotest.Size(8, 8), nsgotest.ManualFrames())
	app.TriggerGPUDeviceLost("id:pbr-lm-lost-view", nsgotest.GPULostContextLost, "context lost")
	app.Settle()
	app.Post(func() {
		if _, err := render3d.PBRLightmapBindGroupLayout(capturedScope, capturedDev); !errors.Is(err, gpu.ErrDeviceLost) {
			t.Errorf("PBRLightmapBindGroupLayout(lost dev) = %v, want ErrDeviceLost", err)
		}
		if _, err := render3d.NewGPUPBRLightmap(capturedScope, capturedDev, render3d.DefaultPBRLightmap(), render3d.PBRLightmapOptions{}); !errors.Is(err, gpu.ErrDeviceLost) {
			t.Errorf("NewGPUPBRLightmap(lost dev) = %v, want ErrDeviceLost", err)
		}
	})
	app.Settle()

	// Invalid ShadowmaskChannel configurations must fail Validate.
	badChannels := []render3d.ShadowmaskChannel{
		{Kind: render3d.ShadowmaskDirectional, Index: -1},
		{Kind: render3d.ShadowmaskDirectional, Index: render3d.MaxDirectionalLights},
		{Kind: render3d.ShadowmaskPoint, Index: -1},
		{Kind: render3d.ShadowmaskPoint, Index: render3d.MaxPointLights},
		{Kind: render3d.ShadowmaskSpot, Index: -1},
		{Kind: render3d.ShadowmaskSpot, Index: render3d.MaxSpotLights},
		{Kind: render3d.ShadowmaskLightKind(99), Index: 0},
	}
	for i, ch := range badChannels {
		cfg := render3d.DefaultPBRLightmap()
		cfg.ShadowmaskChannels[0] = ch
		if err := cfg.Validate(); !errors.Is(err, render3d.ErrInvalidLightmap) {
			t.Errorf("bad shadowmask channel %d (%+v): err = %v, want ErrInvalidLightmap", i, ch, err)
		}
	}
}

func TestEvaluatePBRLightmapPointSpotShadowmaskAndDegenerateDirection(t *testing.T) {
	mat := render3d.DefaultMaterial()
	mat.BaseColorFactor = [4]float32{0.8, 0.8, 0.8, 1}
	mat.MetallicFactor = 0.0
	mat.RoughnessFactor = 0.7

	rig := render3d.LightRig{
		Point: []render3d.PointLight{{
			Position:  math3d.Vec3{X: 0, Y: 2, Z: 0},
			Color:     math3d.Vec3{X: 1, Y: 0, Z: 0},
			Intensity: 6,
			Range:     10,
		}},
		Spot: []render3d.SpotLight{{
			Position:       math3d.Vec3{X: 0, Y: 2, Z: 0},
			Direction:      math3d.Vec3{X: 0, Y: -1, Z: 0},
			Color:          math3d.Vec3{X: 0, Y: 0, Z: 1},
			Intensity:      6,
			Range:          10,
			InnerConeAngle: 0.4,
			OuterConeAngle: 0.8,
		}},
	}
	channels := [render3d.MaxShadowmaskChannels]render3d.ShadowmaskChannel{
		1: {Kind: render3d.ShadowmaskPoint, Index: 0}, // G channel -> point 0 (red)
		2: {Kind: render3d.ShadowmaskSpot, Index: 0},  // B channel -> spot 0 (blue)
	}
	evalMask := func(g, b float32) render3d.PBRLightmapEvalResult {
		return render3d.EvaluatePBRLightmap(render3d.PBRLightmapEvalInput{
			Material:           mat,
			Rig:                rig,
			HasLightmap:        true,
			LightmapSample:     [4]float32{0.05, 0.05, 0.05, 1},
			Encoding:           render3d.LightmapLinear,
			Intensity:          1,
			HasShadowmask:      true,
			ShadowmaskSample:   [4]float32{1, g, b, 1},
			ShadowmaskChannels: channels,
			WorldPos:           math3d.Vec3Zero(),
			Normal:             math3d.Vec3Up(),
			ViewDir:            math3d.Vec3Up(),
			FrontFacing:        true,
		})
	}
	bothLit := evalMask(1, 1)
	pointMasked := evalMask(0, 1)
	spotMasked := evalMask(1, 0)
	if pointMasked.Direct.X > 1e-5 || pointMasked.Direct.Z <= 0.1 {
		t.Errorf("point shadowmask G=0 should zero red point light while preserving blue spot: %+v", pointMasked.Direct)
	}
	if spotMasked.Direct.Z > 1e-5 || spotMasked.Direct.X <= 0.1 {
		t.Errorf("spot shadowmask B=0 should zero blue spot light while preserving red point: %+v", spotMasked.Direct)
	}
	if math.Abs(float64(bothLit.Direct.X-spotMasked.Direct.X)) > 1e-4 || math.Abs(float64(bothLit.Direct.Z-pointMasked.Direct.Z)) > 1e-4 {
		t.Errorf("shadowmask channels must act independently: both=%+v ptMasked=%+v spMasked=%+v", bothLit.Direct, pointMasked.Direct, spotMasked.Direct)
	}

	// Degenerate directional texel {0.5, 0.5, 0.5, 1.0} decodes to zero vector; must fall back cleanly to geomN without NaN/Inf.
	degen := render3d.EvaluatePBRLightmap(render3d.PBRLightmapEvalInput{
		Material:               mat,
		HasLightmap:            true,
		LightmapSample:         [4]float32{0.4, 0.4, 0.4, 1},
		Encoding:               render3d.LightmapLinear,
		Intensity:              1,
		HasDirectionalLightmap: true,
		DirectionalSample:      [4]float32{0.5, 0.5, 0.5, 1.0},
		WorldPos:               math3d.Vec3Zero(),
		Normal:                 math3d.Vec3Up(),
		ViewDir:                math3d.Vec3Up(),
		FrontFacing:            true,
	})
	for _, v := range []float32{degen.Indirect.X, degen.Indirect.Y, degen.Indirect.Z, degen.Linear.X, degen.Linear.Y, degen.Linear.Z} {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			t.Fatalf("degenerate directional texel produced non-finite output: %+v", degen)
		}
	}
	if degen.Indirect.X <= 0.1 {
		t.Errorf("degenerate directional texel collapsed indirect irradiance: %+v", degen.Indirect)
	}
}
