package scenemodel_test

import (
	"bytes"
	"image"
	"image/png"
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/quality"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func renderSceneWithCamera(t *testing.T, built *scenemodel.Built, w, h int, cam *scene3d.Camera) *image.RGBA {
	t.Helper()
	return renderSceneSampled(t, built, w, h, cam, 1)
}

// renderSceneSampled is renderSceneWithCamera on a software GPU whose swapchain has samples samples per pixel, drawn by a Renderer created with the same RendererOptions.SampleCount.
func renderSceneSampled(t *testing.T, built *scenemodel.Built, w, h int, cam *scene3d.Camera, samples int) *image.RGBA {
	t.Helper()
	sr := gpu.NewSoftwareRendererWithConfig(w, h, gpu.FormatUndefined, gpu.FormatDepth24Plus, samples)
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

func TestEnvironmentResolvesSSAO(t *testing.T) {
	doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Environment: &sceneformat.EnvironmentDoc{
		SSAO: &sceneformat.SSAODoc{Radius: 1.1, Intensity: 2.25, Samples: 8},
	}}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !built.Environment.HasSSAO {
		t.Fatal("HasSSAO = false")
	}
	got := built.Environment.SSAO
	if got.Radius != 1.1 || got.Intensity != 2.25 || got.SampleCount != 8 {
		t.Fatalf("SSAO = %+v", got)
	}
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
}
