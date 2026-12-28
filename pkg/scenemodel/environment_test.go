package scenemodel_test

import (
	"bytes"
	"image"
	"image/png"
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/quality"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func renderSceneWithCamera(t *testing.T, built *scenemodel.Built, w, h int, cam *scene3d.Camera) *image.RGBA {
	t.Helper()
	return renderSceneSampled(t, built, w, h, cam, 1)
}

func TestCameraDepthOfFieldResolvesDefaultsAndProjection(t *testing.T) {
	c := &scenemodel.Camera{Doc: sceneformat.Camera3DDoc{DOF: &sceneformat.DOFDoc{MaxBlur: 8}}}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(60), 1, 0.25, 80)
	cfg, ok := c.DepthOfField(cam, 2)
	if !ok {
		t.Fatal("DepthOfField returned disabled")
	}
	if cfg.FocusDistance != 5 || cfg.FocusRange != 2 || cfg.MaxBlurRadius != 16 || !math3d.ApproxEqual(cfg.Near, 0.25, 1e-4) || !math3d.ApproxEqual(cfg.Far, 80, 0.01) || cfg.Orthographic {
		t.Fatalf("DepthOfField config = %+v", cfg)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("DepthOfField config invalid: %v", err)
	}
	c.Doc.DOF.FocusDistance = 11
	c.Doc.DOF.FocusRange = 3
	cfg, ok = c.DepthOfField(cam, 1)
	if !ok || cfg.FocusDistance != 11 || cfg.FocusRange != 3 || cfg.MaxBlurRadius != 8 {
		t.Fatalf("explicit DepthOfField config = %+v, enabled=%v", cfg, ok)
	}
	c.Doc.DOF.MaxBlur = 0
	if _, ok := c.DepthOfField(cam, 1); ok {
		t.Fatal("zero maxBlur should disable depth of field")
	}
}

func TestCameraDepthOfFieldOrthographic(t *testing.T) {
	c := &scenemodel.Camera{Doc: sceneformat.Camera3DDoc{DOF: &sceneformat.DOFDoc{FocusDistance: 4, FocusRange: 1, MaxBlur: 3}}}
	cam := scene3d.NewOrthographicCamera(math3d.Vec3Zero(), 10, 1, 0.5, 40)
	cfg, ok := c.DepthOfField(cam, 1)
	if !ok || !cfg.Orthographic || !math3d.ApproxEqual(cfg.Near, 0.5, 1e-4) || !math3d.ApproxEqual(cfg.Far, 40, 0.01) {
		t.Fatalf("orthographic DepthOfField config = %+v, enabled=%v", cfg, ok)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("orthographic DepthOfField config invalid: %v", err)
	}
}

func TestBuiltActiveDepthOfField(t *testing.T) {
	built, err := scenemodel.Build(withDOF(renderImageDoc(false), "cam_top", focusOnBox()), scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	// The active camera is cam_main, which has no dof; cam_top's does not leak into it.
	if cfg, ok := built.ActiveDepthOfField(1.5, 1); ok {
		t.Fatalf("ActiveDepthOfField without dof on the active camera = %+v, want disabled", cfg)
	}
	built, err = scenemodel.Build(withDOF(renderImageDoc(false), "cam_main", focusOnBox()), scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cfg, ok := built.ActiveDepthOfField(1.5, 2)
	if !ok || cfg.FocusDistance != 5 || cfg.FocusRange != 0.5 || cfg.MaxBlurRadius != 12 || cfg.Orthographic {
		t.Fatalf("ActiveDepthOfField = %+v, enabled=%v", cfg, ok)
	}
	// cam_main leaves near and far at 0.1 and 1000; far comes back from the float32 projection matrix within a few units.
	if !math3d.ApproxEqual(cfg.Near, 0.1, 1e-4) || !math3d.ApproxEqual(cfg.Far, 1000, 5) {
		t.Fatalf("ActiveDepthOfField clip planes = %v, %v, want 0.1, 1000", cfg.Near, cfg.Far)
	}
	var nilBuilt *scenemodel.Built
	if _, ok := nilBuilt.ActiveDepthOfField(1, 1); ok {
		t.Fatal("nil Built reports depth of field")
	}
}

// renderSceneSampled is renderSceneWithCamera on a software GPU whose swapchain has samples samples per pixel, drawn by a Renderer created with the same RendererOptions.SampleCount.
func renderSceneSampled(t *testing.T, built *scenemodel.Built, w, h int, cam *scene3d.Camera, samples int) *image.RGBA {
	t.Helper()
	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus, SampleCount: samples})
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "env-test", SampleCount: samples})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	enc := dev.BeginEncoder()
	r.RecordShadows(enc)
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "env-test",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: r.ClearColor(core.RGB(0x10141c))}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.DrawSky(pass)
	r.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	src := sr.Image()
	img := image.NewRGBA(src.Bounds())
	copy(img.Pix, src.Pix)
	return img
}

func makeTinyHDRBytes() []byte {
	var buf bytes.Buffer
	buf.WriteString("#?RADIANCE\nFORMAT=32-bit_rle_rgbe\n\n-Y 2 +X 4\n")
	// Top row (bright sky blue-white)
	for range 4 {
		buf.Write([]byte{140, 180, 250, 130})
	}
	// Bottom row (warm ground)
	for range 4 {
		buf.Write([]byte{180, 140, 100, 128})
	}
	return buf.Bytes()
}

func TestBuildAndRenderLightsSkyFogTonemapAndCamera(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Lit Scene",
		Environment: &sceneformat.EnvironmentDoc{
			Sky: &sceneformat.SkyDoc{
				Kind:    sceneformat.SkyGradient,
				Zenith:  "#1a4fa0",
				Horizon: "#b8cde0",
				Ground:  "#2b2622",
			},
			AmbientColor:     "#203040",
			AmbientIntensity: sceneformat.Float32(0.2),
			IBLIntensity:     sceneformat.Float32(0.4),
			Fog: &sceneformat.FogDoc{
				Mode:  sceneformat.FogLinear,
				Color: "#d0a080",
				Start: 4,
				End:   12,
			},
			Tonemapping: sceneformat.TonemapACES,
			Exposure:    sceneformat.Float32(1.1),
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{
					ID:    "sun",
					RotX:  -0.9,
					RotY:  0.4,
					Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Color: "#fff4d8", Intensity: sceneformat.Float32(3), Shadows: true},
				},
				{
					ID:    "lamp",
					X:     -1.5,
					Y:     1.2,
					PosZ:  1.2,
					Light: &sceneformat.LightDoc{Kind: sceneformat.LightPoint, Color: "#ff5522", Intensity: sceneformat.Float32(5), Range: 6},
				},
				{
					ID:   "spot",
					X:    1.5,
					Y:    2.5,
					PosZ: 1.0,
					RotX: -1.1,
					Light: &sceneformat.LightDoc{
						Kind:      sceneformat.LightSpot,
						Color:     "#44ccff",
						Intensity: sceneformat.Float32(6),
						Range:     8,
						InnerCone: 12,
						OuterCone: sceneformat.Float32(30),
					},
				},
				{
					ID:     "floor",
					ScaleX: sceneformat.Float32(16),
					ScaleZ: sceneformat.Float32(16),
					Mesh:   sceneformat.MeshPlane,
				},
				{
					ID:   "near_box",
					Y:    0.5,
					PosZ: 0,
					Mesh: sceneformat.MeshBox,
				},
				{
					ID:   "far_box",
					X:    2.2,
					Y:    0.5,
					PosZ: -7,
					Mesh: sceneformat.MeshBox,
				},
				{
					ID:   "cam_ortho",
					Y:    8,
					RotX: -float32(math.Pi / 2),
					Camera: &sceneformat.Camera3DDoc{
						Projection:  sceneformat.ProjectionOrthographic,
						OrthoHeight: sceneformat.Float32(10),
					},
				},
				{
					ID:   "cam_main",
					X:    0,
					Y:    2.2,
					PosZ: 4.5,
					RotX: -0.35,
					Camera: &sceneformat.Camera3DDoc{
						Projection: sceneformat.ProjectionPerspective,
						FOV:        sceneformat.Float32(50),
						Near:       sceneformat.Float32(0.1),
						Far:        sceneformat.Float32(50),
						Current:    true,
					},
				},
			},
		}},
	}

	world := scene3d.NewScene()
	built, err := scenemodel.Build(doc, world.Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !built.HasSceneLighting() {
		t.Fatal("HasSceneLighting = false, want true")
	}
	if len(built.Lights) != 3 || len(built.Cameras) != 2 {
		t.Fatalf("built %d lights and %d cameras, want 3 and 2", len(built.Lights), len(built.Cameras))
	}
	rig := built.LightRig()
	if len(rig.Directional) != 1 || len(rig.Point) != 1 || len(rig.Spot) != 1 {
		t.Fatalf("LightRig counts = %d/%d/%d, want 1/1/1", len(rig.Directional), len(rig.Point), len(rig.Spot))
	}
	camObj, ok := built.ActiveCameraObject()
	if !ok || camObj.Object != "cam_main" {
		t.Fatalf("ActiveCameraObject = %v, %v, want cam_main", camObj, ok)
	}
	const w, h = 128, 96
	cam, ok := built.ActiveCamera(float32(w) / h)
	if !ok || cam == nil {
		t.Fatal("ActiveCamera returned none")
	}

	img := renderSceneWithCamera(t, built, w, h, cam)
	// Top of frame should show blue-tinted gradient sky.
	top := img.RGBAAt(w/2, 2)
	if top.B <= top.R {
		t.Errorf("top sky pixel %v should be bluer than red", top)
	}

	// Render again without fog and verify far_box pixel shifts toward fog color when fog is on.
	docNoFog := doc.Clone()
	docNoFog.Environment.Fog = nil
	worldNoFog := scene3d.NewScene()
	builtNoFog, err := scenemodel.Build(docNoFog, worldNoFog.Root(), nil)
	if err != nil {
		t.Fatalf("Build no fog: %v", err)
	}
	camNoFog, _ := builtNoFog.ActiveCamera(float32(w) / h)
	imgNoFog := renderSceneWithCamera(t, builtNoFog, w, h, camNoFog)

	clip := cam.ViewProj().MulVec4(math3d.Vec3{X: 2.2, Y: 0.5, Z: -6.5}.Vec4(1))
	fx := int((clip.X/clip.W + 1) / 2 * w)
	fy := int((1 - clip.Y/clip.W) / 2 * h)
	withFog := img.RGBAAt(fx, fy)
	withoutFog := imgNoFog.RGBAAt(fx, fy)
	if withFog == withoutFog {
		t.Errorf("far box pixel (%d,%d) identical with and without fog: %v", fx, fy, withFog)
	}
}

func TestBuildAndRenderHDRSkyAndIBL(t *testing.T) {
	fsys := fstest.MapFS{
		"env/studio.hdr": {Data: makeTinyHDRBytes()},
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Environment: &sceneformat.EnvironmentDoc{
			Sky: &sceneformat.SkyDoc{
				Kind: sceneformat.SkyHDR,
				HDR:  "env/studio.hdr",
			},
			AmbientIntensity: sceneformat.Float32(0),
			Tonemapping:      sceneformat.TonemapReinhard,
			Exposure:         sceneformat.Float32(1.0),
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "sphere", Mesh: sceneformat.MeshSphere},
				{ID: "cam", PosZ: 3, Camera: &sceneformat.Camera3DDoc{Current: true}},
			},
		}},
	}
	world := scene3d.NewScene()
	built, err := scenemodel.Build(doc, world.Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build HDR: %v", err)
	}
	if built.Environment.SkyCubemap == nil || built.Environment.IBLPrefilter == nil || built.Environment.IBLIntensity != 1 {
		t.Fatalf("HDR sky did not build cubemap and IBL: %+v", built.Environment)
	}
	cam, _ := built.ActiveCamera(4.0 / 3.0)
	img := renderSceneWithCamera(t, built, 64, 48, cam)
	// Center of sphere should be lit by IBL alone (ambient is 0 and there are no punctual lights).
	center := img.RGBAAt(32, 24)
	if center.R == 0 && center.G == 0 && center.B == 0 {
		t.Errorf("sphere center is black %v, expected HDR IBL illumination", center)
	}
}

func TestHDRSkyRadianceSize(t *testing.T) {
	fsys := fstest.MapFS{"env/studio.hdr": {Data: makeTinyHDRBytes()}}
	base := &sceneformat.SceneDoc{
		Version:     sceneformat.CurrentVersion,
		Environment: &sceneformat.EnvironmentDoc{Sky: &sceneformat.SkyDoc{Kind: sceneformat.SkyHDR, HDR: "env/studio.hdr"}},
		Layers:      []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "cam", Camera: &sceneformat.Camera3DDoc{Current: true}}}}},
	}
	built, err := scenemodel.Build(base, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build default HDR: %v", err)
	}
	if got := built.Environment.SkyCubemap.Size; got != 16 {
		t.Fatalf("default tiny HDR face size = %d, want 16", got)
	}

	doc := base.Clone()
	doc.Environment.Sky.RadianceSize = 128
	built, err = scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build requested HDR: %v", err)
	}
	if got := built.Environment.SkyCubemap.Size; got != 128 {
		t.Fatalf("requested HDR face size = %d, want 128", got)
	}
	if built.Environment.IBLPrefilter == nil || built.Environment.IBLPrefilter.Size != 16 {
		t.Fatalf("HDR IBL prefilter size = %v, want 16", built.Environment.IBLPrefilter)
	}
}

func TestActiveCameraObjectSkipsHiddenAndDisabled(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "cam1", PosZ: 5, Camera: &sceneformat.Camera3DDoc{Current: true}},
				{ID: "cam2", PosZ: 10, Camera: &sceneformat.Camera3DDoc{}},
			},
		}},
	}
	world := scene3d.NewScene()
	built, err := scenemodel.Build(doc, world.Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	c, ok := built.ActiveCameraObject()
	if !ok || c.Object != "cam1" {
		t.Fatalf("initial ActiveCameraObject = (%v, %v), want cam1", c, ok)
	}
	built.Objects["cam1"].SetVisible(false)
	c, ok = built.ActiveCameraObject()
	if !ok || c.Object != "cam2" {
		t.Fatalf("after hiding cam1, ActiveCameraObject = (%v, %v), want cam2", c, ok)
	}
	built.Objects["cam2"].SetEnabled(false)
	if c, ok = built.ActiveCameraObject(); ok || c != nil {
		t.Fatalf("after disabling cam2, ActiveCameraObject = (%v, %v), want (nil, false)", c, ok)
	}
}

func TestBuildEnvironmentGradingAutoExposureSSRAndQuality(t *testing.T) {
	cubeData := []byte("LUT_3D_SIZE 2\n0 0 0\n1 0 0\n0 1 0\n1 1 0\n0 0 1\n1 0 1\n0 1 1\n1 1 1\n")
	id4, err := render3d.IdentityLUT(4)
	if err != nil {
		t.Fatal(err)
	}
	strip4, err := id4.StripImage()
	if err != nil {
		t.Fatal(err)
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, strip4); err != nil {
		t.Fatal(err)
	}

	fsys := fstest.MapFS{
		"luts/look.cube": {Data: cubeData},
		"luts/look.png":  {Data: pngBuf.Bytes()},
	}
	assets := scenemodel.NewAssets(fsys)

	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Graded SSR",
		Environment: &sceneformat.EnvironmentDoc{
			Tonemapping: sceneformat.TonemapACES,
			Exposure:    sceneformat.Float32(1.0),
			Adjustments: &sceneformat.ColorAdjustDoc{
				Brightness:  1.1,
				Contrast:    1.15,
				Saturation:  0.95,
				LUT:         "luts/look.cube",
				LUTStrength: sceneformat.Float32(0.8),
			},
			AutoExposure: &sceneformat.AutoExposureDoc{
				MinEV: -3,
				MaxEV: 3,
				Speed: 2.5,
				Scale: 1.1,
			},
			SSR: &sceneformat.SSRDoc{
				MaxSteps:        48,
				FadeIn:          0.05,
				FadeOut:         0.25,
				DepthTolerance:  0.12,
				RoughnessCutoff: sceneformat.Float32(0.45),
			},
		},
		Layers: []sceneformat.LayerDoc{{Name: "world"}},
	}

	world := scene3d.NewScene()
	built, err := scenemodel.Build(doc, world.Root(), assets)
	if err != nil {
		t.Fatalf("Build(.cube LUT): %v", err)
	}
	env := built.Environment
	if env.LUTPath != "luts/look.cube" || env.LUTImage == nil || env.LUTImage.Bounds().Dx() != 4 || env.LUTImage.Bounds().Dy() != 2 {
		t.Fatalf("unexpected cube LUT strip: path=%q img=%v", env.LUTPath, env.LUTImage)
	}
	if env.ColorAdjust.Brightness != 1.1 || env.ColorAdjust.Contrast != 1.15 || env.ColorAdjust.Saturation != 0.95 || env.ColorAdjust.LUTStrength != 0.8 {
		t.Fatalf("unexpected ColorAdjust: %+v", env.ColorAdjust)
	}
	if !env.HasAutoExposure || !env.AutoExposure.Enabled || env.AutoExposure.MinEV != -3 || env.AutoExposure.MaxEV != 3 || env.AutoExposure.Speed != 2.5 || env.AutoExposure.Scale != 1.1 {
		t.Fatalf("unexpected AutoExposure: has=%v cfg=%+v", env.HasAutoExposure, env.AutoExposure)
	}
	if !env.HasSSR || env.SSR.MaxSteps != 48 || env.SSR.RoughnessCutoff != 0.45 || env.SSR.DepthTolerance != 0.12 {
		t.Fatalf("unexpected SSR: has=%v cfg=%+v", env.HasSSR, env.SSR)
	}

	// Quality presets disable SSR and auto exposure on Low, keep them on Medium/High.
	lowEnv := env.ForQuality(quality.DefaultPreset(quality.Low))
	if lowEnv.HasSSR || lowEnv.HasAutoExposure || lowEnv.AutoExposure.Enabled {
		t.Fatalf("Low quality preset did not disable SSR and auto exposure: ssr=%v ae=%v/%v", lowEnv.HasSSR, lowEnv.HasAutoExposure, lowEnv.AutoExposure.Enabled)
	}
	highEnv := env.ForQuality(quality.DefaultPreset(quality.High))
	if !highEnv.HasSSR || !highEnv.HasAutoExposure || !highEnv.AutoExposure.Enabled {
		t.Fatalf("High quality preset should keep SSR and auto exposure enabled: ssr=%v ae=%v/%v", highEnv.HasSSR, highEnv.HasAutoExposure, highEnv.AutoExposure.Enabled)
	}

	// PNG strip LUT also loads and validates cleanly.
	docPNG := doc.Clone()
	docPNG.Environment.Adjustments.LUT = "luts/look.png"
	builtPNG, err := scenemodel.Build(docPNG, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build(PNG LUT): %v", err)
	}
	if builtPNG.Environment.LUTImage == nil || builtPNG.Environment.LUTImage.Bounds().Dx() != 16 || builtPNG.Environment.LUTImage.Bounds().Dy() != 4 {
		t.Fatalf("unexpected PNG LUT strip: %v", builtPNG.Environment.LUTImage)
	}

	// Missing resolver when LUT is specified fails clearly.
	if _, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil); err == nil {
		t.Fatal("Build with LUT and nil resolver succeeded, want error")
	}
}

func TestBuildEnvironmentSSAOAndForQuality(t *testing.T) {
	// Absent environment.ssao leaves HasSSAO false and SSAO zero.
	plain, err := scenemodel.Build(&sceneformat.SceneDoc{
		Version:     sceneformat.CurrentVersion,
		Environment: &sceneformat.EnvironmentDoc{},
	}, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build plain: %v", err)
	}
	if plain.Environment.HasSSAO || plain.Environment.SSAO != (render3d.SSAOConfig{}) {
		t.Fatalf("plain SSAO = (%v, %+v), want (false, zero)", plain.Environment.HasSSAO, plain.Environment.SSAO)
	}

	// Empty ssao block enables SSAO with render3d.DefaultSSAOConfig() values.
	defDoc, err := sceneformat.Parse([]byte("version: 4\nenvironment:\n  ssao: {}\n"))
	if err != nil {
		t.Fatalf("Parse default ssao: %v", err)
	}
	defBuilt, err := scenemodel.Build(defDoc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build default ssao: %v", err)
	}
	wantDef := render3d.DefaultSSAOConfig()
	if !defBuilt.Environment.HasSSAO || defBuilt.Environment.SSAO != wantDef {
		t.Fatalf("default SSAO = (%v, %+v), want (true, %+v)", defBuilt.Environment.HasSSAO, defBuilt.Environment.SSAO, wantDef)
	}

	// Explicit overrides update radius, intensity and sample count; samples: 0 keeps the default.
	overDoc, err := sceneformat.Parse([]byte("version: 4\nenvironment:\n  ssao:\n    radius: 0.4\n    intensity: 1.8\n    samples: 8\n"))
	if err != nil {
		t.Fatalf("Parse override ssao: %v", err)
	}
	overBuilt, err := scenemodel.Build(overDoc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build override ssao: %v", err)
	}
	got := overBuilt.Environment.SSAO
	if !overBuilt.Environment.HasSSAO || got.Radius != 0.4 || got.Intensity != 1.8 || got.SampleCount != 8 || got.Bias != wantDef.Bias || got.Power != wantDef.Power || got.BlurRadius != wantDef.BlurRadius {
		t.Fatalf("override SSAO = (%v, %+v)", overBuilt.Environment.HasSSAO, got)
	}

	zeroSamplesDoc, err := sceneformat.Parse([]byte("version: 4\nenvironment:\n  ssao:\n    radius: 0.5\n    samples: 0\n"))
	if err != nil {
		t.Fatalf("Parse zero samples ssao: %v", err)
	}
	zeroSamplesBuilt, err := scenemodel.Build(zeroSamplesDoc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build zero samples ssao: %v", err)
	}
	if !zeroSamplesBuilt.Environment.HasSSAO || zeroSamplesBuilt.Environment.SSAO.Radius != 0.5 || zeroSamplesBuilt.Environment.SSAO.Intensity != wantDef.Intensity || zeroSamplesBuilt.Environment.SSAO.SampleCount != wantDef.SampleCount {
		t.Fatalf("partial override SSAO = (%v, %+v)", zeroSamplesBuilt.Environment.HasSSAO, zeroSamplesBuilt.Environment.SSAO)
	}

	// ForQuality disables SSAO when preset.Effects is false (Low) and keeps it on Medium and High.
	lowEnv := overBuilt.Environment.ForQuality(quality.DefaultPreset(quality.Low))
	if lowEnv.HasSSAO {
		t.Fatal("Low quality preset did not disable HasSSAO")
	}
	medEnv := overBuilt.Environment.ForQuality(quality.DefaultPreset(quality.Medium))
	if !medEnv.HasSSAO {
		t.Fatal("Medium quality preset disabled HasSSAO")
	}
	highEnv := overBuilt.Environment.ForQuality(quality.DefaultPreset(quality.High))
	if !highEnv.HasSSAO {
		t.Fatal("High quality preset disabled HasSSAO")
	}
}

func TestBuildEnvironmentSkyClearColorIgnoresColorAdjust(t *testing.T) {
	build := func(adj *sceneformat.ColorAdjustDoc) scenemodel.Environment {
		t.Helper()
		doc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Name:    "Sky",
			Environment: &sceneformat.EnvironmentDoc{
				Tonemapping: sceneformat.TonemapACES,
				Adjustments: adj,
				Sky:         &sceneformat.SkyDoc{Kind: sceneformat.SkyColor, Color: "#3366ff"},
			},
			Layers: []sceneformat.LayerDoc{{Name: "world"}},
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		return built.Environment
	}
	plain := build(nil)
	graded := build(&sceneformat.ColorAdjustDoc{Saturation: 0.2, Brightness: 1.5})
	if graded.SkyClearColor != plain.SkyClearColor {
		t.Fatalf("SkyClearColor with adjustments = %v, want ungraded %v (Renderer does not grade geometry)", graded.SkyClearColor, plain.SkyClearColor)
	}
	if !graded.ToneMap.Adjust.Enabled || graded.ToneMap.Adjust.Saturation != 0.2 {
		t.Fatalf("ToneMap.Adjust = %+v, want the resolved adjustments for callers driving their own ToneMapPass", graded.ToneMap.Adjust)
	}
}

func TestBuildEnvironmentAutoExposureDefaultsEVRange(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version:     sceneformat.CurrentVersion,
		Name:        "AE",
		Environment: &sceneformat.EnvironmentDoc{AutoExposure: &sceneformat.AutoExposureDoc{Speed: 3}},
		Layers:      []sceneformat.LayerDoc{{Name: "world"}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	ae := built.Environment.AutoExposure
	if !built.Environment.HasAutoExposure || ae.MinEV != -4 || ae.MaxEV != 4 || ae.Speed != 3 {
		t.Fatalf("AutoExposure = %+v (has=%v), want default EV range [-4, 4] and speed 3", ae, built.Environment.HasAutoExposure)
	}
}

// TestEnvironmentAntialiasingSelectsSampleCount builds environment.antialiasing into Environment.Antialiasing and renders an msaa4x scene, sky included, with RendererOptions.SampleCount taken from it (#3083).
func TestEnvironmentAntialiasingSelectsSampleCount(t *testing.T) {
	for _, tc := range []struct {
		doc  string
		want render3d.AAMode
	}{
		{"", render3d.AANone},
		{"none", render3d.AANone},
		{"fxaa", render3d.AAFXAA},
		{"smaa", render3d.AASMAA},
		{"msaa2x", render3d.AAMSAA2x},
		{"msaa4x", render3d.AAMSAA4x},
	} {
		doc := &sceneformat.SceneDoc{
			Version:     sceneformat.CurrentVersion,
			Environment: &sceneformat.EnvironmentDoc{Antialiasing: tc.doc},
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
		if err != nil {
			t.Fatalf("Build(antialiasing %q): %v", tc.doc, err)
		}
		if got := built.Environment.Antialiasing; got != tc.want {
			t.Errorf("antialiasing %q: Environment.Antialiasing = %v, want %v", tc.doc, got, tc.want)
		}
	}

	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Environment: &sceneformat.EnvironmentDoc{
			Sky:          &sceneformat.SkyDoc{Kind: sceneformat.SkyGradient, Zenith: "#1a4fa0", Horizon: "#b8cde0", Ground: "#2b2622"},
			Antialiasing: "msaa4x",
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "sun", RotX: -0.9, Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Intensity: sceneformat.Float32(3)}},
				{ID: "box", Mesh: sceneformat.MeshBox},
				{ID: "cam", Y: 1, PosZ: 3, RotX: -0.3, Camera: &sceneformat.Camera3DDoc{Current: true}},
			},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	const w, h = 64, 48
	cam, _ := built.ActiveCamera(float32(w) / h)
	img := renderSceneSampled(t, built, w, h, cam, built.Environment.Antialiasing.SampleCount())
	if top := img.RGBAAt(w/2, 1); top.B <= top.R {
		t.Errorf("top pixel %v should show the blue sky", top)
	}
	if mid := img.RGBAAt(w/2, h/2); mid == img.RGBAAt(w/2, 1) {
		t.Errorf("center pixel %v shows the sky, want the box", mid)
	}
}

// TestEnvironmentAntialiasingSMAARenderImage verifies that environment.antialiasing: "smaa"
// maps to render3d.AASMAA and runs SMAAPass on both direct and HDR RenderImage paths (#4284).
func TestEnvironmentAntialiasingSMAARenderImage(t *testing.T) {
	makeDoc := func(aa string) *sceneformat.SceneDoc {
		return &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Environment: &sceneformat.EnvironmentDoc{
				Sky:          &sceneformat.SkyDoc{Kind: sceneformat.SkyColor, Color: "#080808"},
				Antialiasing: aa,
			},
			Layers: []sceneformat.LayerDoc{{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{ID: "sun", RotX: -0.7, RotY: 0.4, Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Intensity: sceneformat.Float32(3)}},
					{ID: "box", Mesh: sceneformat.MeshBox, RotZ: 0.35},
					{ID: "cam", PosZ: 3.2, Camera: &sceneformat.Camera3DDoc{Current: true}},
				},
			}},
		}
	}

	const w, h = 64, 64
	for _, hdr := range []bool{false, true} {
		name := "direct"
		if hdr {
			name = "hdr"
		}
		t.Run(name, func(t *testing.T) {
			docNone := makeDoc("none")
			docSMAA := makeDoc("smaa")
			builtSMAA, err := scenemodel.Build(docSMAA, scene3d.NewScene().Root(), nil)
			if err != nil {
				t.Fatalf("Build(smaa): %v", err)
			}
			if builtSMAA.Environment.Antialiasing != render3d.AASMAA {
				t.Fatalf("Antialiasing = %v, want AASMAA", builtSMAA.Environment.Antialiasing)
			}

			opts := scenemodel.RenderImageOptions{Width: w, Height: h, HDR: hdr}
			imgNone, err := scenemodel.RenderImage(docNone, nil, opts)
			if err != nil {
				t.Fatalf("RenderImage(none): %v", err)
			}
			imgSMAA, err := scenemodel.RenderImage(docSMAA, nil, opts)
			if err != nil {
				t.Fatalf("RenderImage(smaa): %v", err)
			}

			var diffPixels int
			for y := range h {
				for x := range w {
					a := imgNone.RGBAAt(x, y)
					b := imgSMAA.RGBAAt(x, y)
					if int(absDiffU8(a.R, b.R))+int(absDiffU8(a.G, b.G))+int(absDiffU8(a.B, b.B)) > 12 {
						diffPixels++
					}
				}
			}
			if diffPixels < 15 {
				t.Errorf("%s: SMAA produced only %d changed silhouette pixels vs none, want >= 15", name, diffPixels)
			}
		})
	}
}

func TestEnvironmentRequiresToneMapPass(t *testing.T) {
	if (scenemodel.Environment{}).RequiresToneMapPass() {
		t.Fatal("empty environment requires tone map pass")
	}
	e := scenemodel.Environment{ColorAdjust: render3d.ColorAdjust{Enabled: true}}
	if !e.RequiresToneMapPass() {
		t.Fatal("color adjustments not detected")
	}
	lut := scenemodel.Environment{LUTImage: image.NewNRGBA(image.Rect(0, 0, 4, 2))}
	if !lut.RequiresToneMapPass() {
		t.Fatal("LUT without enabled color adjustments not detected")
	}

	build := func(env *sceneformat.EnvironmentDoc) scenemodel.Environment {
		t.Helper()
		doc := &sceneformat.SceneDoc{
			Version:     sceneformat.CurrentVersion,
			Name:        "ToneMap",
			Environment: env,
			Layers:      []sceneformat.LayerDoc{{Name: "world"}},
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		return built.Environment
	}
	if build(nil).RequiresToneMapPass() {
		t.Error("scene without an environment requires a tone map pass")
	}
	if build(&sceneformat.EnvironmentDoc{Tonemapping: sceneformat.TonemapACES}).RequiresToneMapPass() {
		t.Error("environment without adjustments requires a tone map pass")
	}
	if !build(&sceneformat.EnvironmentDoc{Adjustments: &sceneformat.ColorAdjustDoc{Saturation: 0.5}}).RequiresToneMapPass() {
		t.Error("environment.adjustments not detected")
	}
	if !build(&sceneformat.EnvironmentDoc{Glow: &sceneformat.GlowDoc{}}).RequiresToneMapPass() {
		t.Error("environment.glow not detected")
	}
	if build(&sceneformat.EnvironmentDoc{Glow: &sceneformat.GlowDoc{Intensity: sceneformat.Float32(0)}}).RequiresToneMapPass() {
		t.Error("environment.glow with intensity 0 should not require a tone map pass")
	}
}

func TestBuildEnvironmentGlowAndQuality(t *testing.T) {
	def := render3d.DefaultBloomConfig()
	tests := []struct {
		name      string
		glow      *sceneformat.GlowDoc
		wantHas   bool
		wantBloom render3d.BloomConfig
	}{
		{
			name:    "nil glow",
			glow:    nil,
			wantHas: false,
		},
		{
			name:    "omitted fields take defaults",
			glow:    &sceneformat.GlowDoc{},
			wantHas: true,
			wantBloom: render3d.BloomConfig{
				Threshold:  def.Threshold,
				SoftKnee:   def.SoftKnee,
				Intensity:  def.Intensity,
				Radius:     def.Radius,
				BlurPasses: def.BlurPasses,
				HalfRes:    false,
			},
		},
		{
			name: "explicit zero threshold and softKnee preserved",
			glow: &sceneformat.GlowDoc{
				Threshold: sceneformat.Float32(0),
				SoftKnee:  sceneformat.Float32(0),
			},
			wantHas: true,
			wantBloom: render3d.BloomConfig{
				Threshold:  0,
				SoftKnee:   0,
				Intensity:  def.Intensity,
				Radius:     def.Radius,
				BlurPasses: def.BlurPasses,
				HalfRes:    false,
			},
		},
		{
			name: "explicit zero intensity kept and disables HasBloom",
			glow: &sceneformat.GlowDoc{
				Intensity: sceneformat.Float32(0),
				Threshold: sceneformat.Float32(0),
				SoftKnee:  sceneformat.Float32(0),
			},
			wantHas: false,
			wantBloom: render3d.BloomConfig{
				Threshold:  0,
				SoftKnee:   0,
				Intensity:  0,
				Radius:     def.Radius,
				BlurPasses: def.BlurPasses,
				HalfRes:    false,
			},
		},
		{
			name: "radius int to float and halfRes true",
			glow: &sceneformat.GlowDoc{
				Intensity: sceneformat.Float32(1.2),
				Threshold: sceneformat.Float32(1.5),
				SoftKnee:  sceneformat.Float32(0.25),
				Radius:    3,
				HalfRes:   true,
			},
			wantHas: true,
			wantBloom: render3d.BloomConfig{
				Threshold:  1.5,
				SoftKnee:   0.25,
				Intensity:  1.2,
				Radius:     3,
				BlurPasses: def.BlurPasses,
				HalfRes:    true,
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			doc := &sceneformat.SceneDoc{
				Version:     sceneformat.CurrentVersion,
				Name:        "Glow",
				Environment: &sceneformat.EnvironmentDoc{Glow: tc.glow},
				Layers:      []sceneformat.LayerDoc{{Name: "world"}},
			}
			built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			if built.Environment.HasBloom != tc.wantHas {
				t.Fatalf("HasBloom = %v, want %v", built.Environment.HasBloom, tc.wantHas)
			}
			if built.Environment.Bloom != tc.wantBloom {
				t.Fatalf("Bloom = %+v, want %+v", built.Environment.Bloom, tc.wantBloom)
			}
		})
	}

	// Quality gating: Low turns HasBloom off; Medium/High keep it on; explicit Preset.Bloom overrides Effects.
	doc := &sceneformat.SceneDoc{
		Version:     sceneformat.CurrentVersion,
		Name:        "GlowQuality",
		Environment: &sceneformat.EnvironmentDoc{Glow: &sceneformat.GlowDoc{Intensity: sceneformat.Float32(1.1)}},
		Layers:      []sceneformat.LayerDoc{{Name: "world"}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !built.Environment.HasBloom {
		t.Fatal("expected HasBloom true before quality filtering")
	}
	if low := built.Environment.ForQuality(quality.DefaultPreset(quality.Low)); low.HasBloom {
		t.Fatal("ForQuality(Low) kept HasBloom enabled")
	}
	if med := built.Environment.ForQuality(quality.DefaultPreset(quality.Medium)); !med.HasBloom {
		t.Fatal("ForQuality(Medium) disabled HasBloom")
	}
	if high := built.Environment.ForQuality(quality.DefaultPreset(quality.High)); !high.HasBloom {
		t.Fatal("ForQuality(High) disabled HasBloom")
	}
	allowTrue := true
	lowOverride := quality.DefaultPreset(quality.Low)
	lowOverride.Bloom = &allowTrue
	if got := built.Environment.ForQuality(lowOverride); !got.HasBloom {
		t.Fatal("ForQuality with Bloom=true override did not keep HasBloom enabled")
	}
	allowFalse := false
	highOverride := quality.DefaultPreset(quality.High)
	highOverride.Bloom = &allowFalse
	if got := built.Environment.ForQuality(highOverride); got.HasBloom {
		t.Fatal("ForQuality with Bloom=false override did not disable HasBloom")
	}

	// Invalid programmatic GlowDoc values (negative radius, NaN/Inf/negative floats) must fail Build.
	for name, bad := range map[string]*sceneformat.GlowDoc{
		"negative radius":    {Radius: -2},
		"negative intensity": {Intensity: sceneformat.Float32(-0.5)},
		"NaN threshold":      {Threshold: sceneformat.Float32(float32(math.NaN()))},
		"Inf softKnee":       {SoftKnee: sceneformat.Float32(float32(math.Inf(1)))},
	} {
		t.Run("invalid_"+name, func(t *testing.T) {
			badDoc := &sceneformat.SceneDoc{
				Version:     sceneformat.CurrentVersion,
				Name:        "BadGlow",
				Environment: &sceneformat.EnvironmentDoc{Glow: bad},
				Layers:      []sceneformat.LayerDoc{{Name: "world"}},
			}
			if _, err := scenemodel.Build(badDoc, scene3d.NewScene().Root(), nil); err == nil {
				t.Errorf("Build succeeded for %s, want error", name)
			}
		})
	}
}

func TestBuildEnvironmentSSAOAndQuality(t *testing.T) {
	doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Environment: &sceneformat.EnvironmentDoc{SSAO: &sceneformat.SSAODoc{Radius: 0.8, Intensity: 2, Samples: 8}}}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !built.Environment.HasSSAO || built.Environment.SSAO.Radius != 0.8 || built.Environment.SSAO.Intensity != 2 || built.Environment.SSAO.SampleCount != 8 {
		t.Fatalf("SSAO = %+v, enabled=%v", built.Environment.SSAO, built.Environment.HasSSAO)
	}
	low := built.Environment.ForQuality(quality.DefaultPreset(quality.Low))
	if low.HasSSAO {
		t.Fatal("low quality kept SSAO")
	}
	high := built.Environment.ForQuality(quality.DefaultPreset(quality.High))
	if !high.HasSSAO {
		t.Fatal("high quality disabled SSAO")
	}
	// SSAO follows the effects budget, not the SSR override: a preset may drop reflections and keep other post effects.
	noSSR := false
	ssrOff := quality.DefaultPreset(quality.High)
	ssrOff.SSR = &noSSR
	if !built.Environment.ForQuality(ssrOff).HasSSAO {
		t.Fatal("disabling only SSR disabled SSAO")
	}
}

func TestBuildEnvironmentSSAOZeroFieldsKeepDefaults(t *testing.T) {
	doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Environment: &sceneformat.EnvironmentDoc{SSAO: &sceneformat.SSAODoc{}}}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if want := render3d.DefaultSSAOConfig(); !built.Environment.HasSSAO || built.Environment.SSAO != want {
		t.Fatalf("SSAO = %+v, enabled=%v, want the defaults %+v and enabled", built.Environment.SSAO, built.Environment.HasSSAO, want)
	}
	none, err := scenemodel.Build(&sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Environment: &sceneformat.EnvironmentDoc{}}, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build without ssao: %v", err)
	}
	if none.Environment.HasSSAO {
		t.Fatal("an environment without an ssao block enabled SSAO")
	}
}
