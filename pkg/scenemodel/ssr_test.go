package scenemodel_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/quality"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

const (
	ssrW = 160
	ssrH = 120
)

const ssrReproSceneYAML = `version: 4
name: SSRFloor
environment:
  sky:
    kind: color
    color: '#202428'
  tonemapping: aces
  ssr:
    maxSteps: 64
    roughnessCutoff: 0.6
layers:
  - name: level
    objects:
      - id: floor
        scaleX: 8
        scaleZ: 8
        mesh: plane
        material: materials/glossy.material.yaml
      - id: cube
        "y": 0.5
        rotY: 0.6
        mesh: box
        material: materials/red.material.yaml
      - id: sun
        rotX: -0.9
        rotY: 0.5
        light:
          kind: directional
          intensity: 3
      - id: cam
        "y": 1.2
        posZ: 4
        rotX: -0.2
        camera:
          fov: 50
          current: true
`

const ssrGlossyMaterialYAML = `type: material
version: 1
name: Glossy
baseColor: '#30343a'
metallic: 0.0
roughness: 0.05
`

const ssrRedMaterialYAML = `type: material
version: 1
name: Red
baseColor: '#c03030'
roughness: 0.8
`

func ssrReproDocAndAssets(t *testing.T, extraFiles fstest.MapFS) (*sceneformat.SceneDoc, *scenemodel.Assets) {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(ssrReproSceneYAML))
	if err != nil {
		t.Fatalf("sceneformat.Parse: %v", err)
	}
	files := fstest.MapFS{
		"materials/glossy.material.yaml": {Data: []byte(ssrGlossyMaterialYAML)},
		"materials/red.material.yaml":    {Data: []byte(ssrRedMaterialYAML)},
	}
	for k, v := range extraFiles {
		files[k] = v
	}
	return doc, scenemodel.NewAssets(files)
}

func encodeSplitPNG(t *testing.T, left, right color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			if x < 8 {
				img.SetNRGBA(x, y, left)
			} else {
				img.SetNRGBA(x, y, right)
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

// floorReflectionRect covers the glossy floor below the red cube in the 160x120 repro shot.
func floorReflectionRect(w, h int) image.Rectangle {
	return image.Rect(w/4, h*58/100, w*3/4, h*92/100)
}

func ssrRegionDiff(a, b *image.RGBA, r image.Rectangle) (maxD int, changed int) {
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			ca, cb := a.RGBAAt(x, y), b.RGBAAt(x, y)
			d := max(int(absDiff(ca.R, cb.R)), max(int(absDiff(ca.G, cb.G)), int(absDiff(ca.B, cb.B))))
			if d > maxD {
				maxD = d
			}
			if d >= 15 {
				changed++
			}
		}
	}
	return maxD, changed
}

func TestSSRGlossyFloorGoldenAndDisabled(t *testing.T) {
	docOn, assets := ssrReproDocAndAssets(t, nil)
	imgOn, err := scenemodel.RenderImage(docOn, assets, scenemodel.RenderImageOptions{Width: ssrW, Height: ssrH})
	if err != nil {
		t.Fatalf("RenderImage SSR on: %v", err)
	}
	assertReference(t, gametest.GoldenPath("", "ssr_glossy_floor"), imgOn)

	docOff, assetsOff := ssrReproDocAndAssets(t, nil)
	disabled := false
	docOff.Environment.SSR.Enabled = &disabled
	imgOff, err := scenemodel.RenderImage(docOff, assetsOff, scenemodel.RenderImageOptions{Width: ssrW, Height: ssrH})
	if err != nil {
		t.Fatalf("RenderImage SSR off: %v", err)
	}
	assertReference(t, gametest.GoldenPath("", "ssr_glossy_floor_disabled"), imgOff)

	// The glossy floor below the red cube must show a clear red reflection.
	floorRect := floorReflectionRect(ssrW, ssrH)
	maxD, changed := ssrRegionDiff(imgOn, imgOff, floorRect)
	if maxD < 35 || changed < 40 {
		t.Fatalf("floor reflection below cube too weak: maxDiff=%d changedPixels=%d (want >=35 and >=40)", maxD, changed)
	}
	// Verify reflected floor pixels gained red relative to blue compared to the unreflected floor.
	redGain := 0
	for y := floorRect.Min.Y; y < floorRect.Max.Y; y++ {
		for x := floorRect.Min.X; x < floorRect.Max.X; x++ {
			on := imgOn.RGBAAt(x, y)
			off := imgOff.RGBAAt(x, y)
			onRedness := int(on.R) - int(on.B)
			offRedness := int(off.R) - int(off.B)
			if onRedness-offRedness > redGain {
				redGain = onRedness - offRedness
			}
		}
	}
	if redGain < 30 {
		t.Fatalf("reflected floor max (R-B) gain = %d, want >= 30 (mirrored red cube)", redGain)
	}

	// Sky pixels at the top must remain identical.
	skyMax, _ := ssrRegionDiff(imgOn, imgOff, image.Rect(0, 0, ssrW, 12))
	if skyMax > 1 {
		t.Errorf("SSR altered sky pixels by %d, want <= 1", skyMax)
	}
}

func TestSSRRoughFloorAndMaterialMapsRespectCutoff(t *testing.T) {
	t.Run("scalar_above_cutoff", func(t *testing.T) {
		roughMat := "type: material\nversion: 1\nname: Matte\nbaseColor: '#30343a'\nmetallic: 0.0\nroughness: 0.8\n"
		docOn, assets := ssrReproDocAndAssets(t, fstest.MapFS{
			"materials/glossy.material.yaml": {Data: []byte(roughMat)},
		})
		imgOn, err := scenemodel.RenderImage(docOn, assets, scenemodel.RenderImageOptions{Width: ssrW, Height: ssrH})
		if err != nil {
			t.Fatalf("RenderImage rough floor SSR on: %v", err)
		}
		docOff, assetsOff := ssrReproDocAndAssets(t, fstest.MapFS{
			"materials/glossy.material.yaml": {Data: []byte(roughMat)},
		})
		disabled := false
		docOff.Environment.SSR.Enabled = &disabled
		imgOff, err := scenemodel.RenderImage(docOff, assetsOff, scenemodel.RenderImageOptions{Width: ssrW, Height: ssrH})
		if err != nil {
			t.Fatalf("RenderImage rough floor SSR off: %v", err)
		}
		if d, x, y := maxChannelDiff(imgOn, imgOff); d > 1 {
			t.Fatalf("floor with roughness 0.8 (> cutoff 0.6) received reflection: diff %d at (%d, %d)", d, x, y)
		}
	})

	t.Run("roughness_map", func(t *testing.T) {
		// Left half (u < 0.5, x < 0 in plane space) is glossy (0.05), right half is matte (0.90).
		roughPNG := encodeSplitPNG(t, color.NRGBA{R: 13, G: 13, B: 13, A: 255}, color.NRGBA{R: 230, G: 230, B: 230, A: 255})
		matYAML := "type: material\nversion: 1\nname: SplitRough\nbaseColor: '#30343a'\nmetallic: 0.0\nroughness: 1.0\nfilter: nearest\nroughnessMap: textures/rough.png\n"
		extra := fstest.MapFS{
			"materials/glossy.material.yaml": {Data: []byte(matYAML)},
			"textures/rough.png":             {Data: roughPNG},
		}
		docOn, assets := ssrReproDocAndAssets(t, extra)
		imgOn, err := scenemodel.RenderImage(docOn, assets, scenemodel.RenderImageOptions{Width: ssrW, Height: ssrH})
		if err != nil {
			t.Fatalf("RenderImage roughnessMap on: %v", err)
		}
		docOff, assetsOff := ssrReproDocAndAssets(t, extra)
		disabled := false
		docOff.Environment.SSR.Enabled = &disabled
		imgOff, err := scenemodel.RenderImage(docOff, assetsOff, scenemodel.RenderImageOptions{Width: ssrW, Height: ssrH})
		if err != nil {
			t.Fatalf("RenderImage roughnessMap off: %v", err)
		}
		leftRect := image.Rect(ssrW/4, ssrH*58/100, ssrW/2-2, ssrH*92/100)
		rightRect := image.Rect(ssrW/2+2, ssrH*58/100, ssrW*3/4, ssrH*92/100)
		leftDiff, _ := ssrRegionDiff(imgOn, imgOff, leftRect)
		rightDiff, _ := ssrRegionDiff(imgOn, imgOff, rightRect)
		if leftDiff < 30 {
			t.Errorf("glossy left half (roughnessMap=0.05) maxDiff = %d, want >= 30", leftDiff)
		}
		if rightDiff > 1 {
			t.Errorf("matte right half (roughnessMap=0.90) maxDiff = %d, want <= 1", rightDiff)
		}
	})

	t.Run("orm_map_green_channel", func(t *testing.T) {
		// R=255 (occlusion), B=0 (metallic); only G carries roughness (left=0.05, right=0.90).
		ormPNG := encodeSplitPNG(t, color.NRGBA{R: 255, G: 13, B: 0, A: 255}, color.NRGBA{R: 255, G: 230, B: 0, A: 255})
		matYAML := "type: material\nversion: 1\nname: SplitORM\nbaseColor: '#30343a'\nmetallic: 0.0\nroughness: 1.0\nfilter: nearest\normMap: textures/orm.png\n"
		extra := fstest.MapFS{
			"materials/glossy.material.yaml": {Data: []byte(matYAML)},
			"textures/orm.png":               {Data: ormPNG},
		}
		docOn, assets := ssrReproDocAndAssets(t, extra)
		imgOn, err := scenemodel.RenderImage(docOn, assets, scenemodel.RenderImageOptions{Width: ssrW, Height: ssrH})
		if err != nil {
			t.Fatalf("RenderImage ormMap on: %v", err)
		}
		docOff, assetsOff := ssrReproDocAndAssets(t, extra)
		disabled := false
		docOff.Environment.SSR.Enabled = &disabled
		imgOff, err := scenemodel.RenderImage(docOff, assetsOff, scenemodel.RenderImageOptions{Width: ssrW, Height: ssrH})
		if err != nil {
			t.Fatalf("RenderImage ormMap off: %v", err)
		}
		leftRect := image.Rect(ssrW/4, ssrH*58/100, ssrW/2-2, ssrH*92/100)
		rightRect := image.Rect(ssrW/2+2, ssrH*58/100, ssrW*3/4, ssrH*92/100)
		leftDiff, _ := ssrRegionDiff(imgOn, imgOff, leftRect)
		rightDiff, _ := ssrRegionDiff(imgOn, imgOff, rightRect)
		if leftDiff < 30 {
			t.Errorf("glossy left half (ormMap G=0.05) maxDiff = %d, want >= 30", leftDiff)
		}
		if rightDiff > 1 {
			t.Errorf("matte right half (ormMap G=0.90) maxDiff = %d, want <= 1", rightDiff)
		}
	})

	t.Run("transparent_excluded_from_normal_roughness", func(t *testing.T) {
		matteFloor := "type: material\nversion: 1\nname: Matte\nbaseColor: '#30343a'\nroughness: 0.9\n"
		glassSheet := "type: material\nversion: 1\nname: Glass\nbaseColor: '#88aacc'\nopacity: 0.25\nroughness: 0.02\n"
		extra := fstest.MapFS{
			"materials/glossy.material.yaml": {Data: []byte(matteFloor)},
			"materials/glass.material.yaml":  {Data: []byte(glassSheet)},
		}
		addGlass := func(doc *sceneformat.SceneDoc) {
			doc.Layers[0].Objects = append(doc.Layers[0].Objects, sceneformat.ObjectDoc{
				ID:       "glass_sheet",
				Y:        0.02,
				ScaleX:   sceneformat.Float32(8),
				ScaleZ:   sceneformat.Float32(8),
				Mesh:     sceneformat.MeshPlane,
				Material: "materials/glass.material.yaml",
			})
		}
		docOn, assets := ssrReproDocAndAssets(t, extra)
		addGlass(docOn)
		imgOn, err := scenemodel.RenderImage(docOn, assets, scenemodel.RenderImageOptions{Width: ssrW, Height: ssrH})
		if err != nil {
			t.Fatalf("RenderImage transparent on: %v", err)
		}
		docOff, assetsOff := ssrReproDocAndAssets(t, extra)
		addGlass(docOff)
		disabled := false
		docOff.Environment.SSR.Enabled = &disabled
		imgOff, err := scenemodel.RenderImage(docOff, assetsOff, scenemodel.RenderImageOptions{Width: ssrW, Height: ssrH})
		if err != nil {
			t.Fatalf("RenderImage transparent off: %v", err)
		}
		if d, x, y := maxChannelDiff(imgOn, imgOff); d > 1 {
			t.Fatalf("transparent glossy plane wrote to normal+roughness target: diff %d at (%d, %d)", d, x, y)
		}
	})
}

func TestSSRForQualityLowMatchesDisabledGolden(t *testing.T) {
	doc, assets := ssrReproDocAndAssets(t, nil)
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !built.Environment.HasSSR {
		t.Fatal("expected HasSSR before ForQuality(Low)")
	}
	built.Environment = built.Environment.ForQuality(quality.DefaultPreset(quality.Low))
	if built.Environment.HasSSR {
		t.Fatal("ForQuality(Low) did not disable HasSSR")
	}

	cam, ok := built.ActiveCamera(float32(ssrW) / float32(ssrH))
	if !ok {
		t.Fatal("ActiveCamera returned none")
	}

	// Path 1: caller checks r.HasSSR() and skips RecordPost.
	srDirect := gpu.NewSoftwareRendererFromConfig(ssrW, ssrH, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth32Float})
	defer srDirect.Close()
	rDirect, err := scenemodel.NewRenderer(nil, srDirect.Device(), built, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("NewRenderer direct: %v", err)
	}
	defer rDirect.Close()
	if rDirect.HasSSR() {
		t.Fatal("rDirect.HasSSR() = true after ForQuality(Low), want false")
	}
	rDirect.SetViewport(ssrW, ssrH)
	if _, err := rDirect.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	enc := srDirect.Device().BeginEncoder()
	rDirect.RecordScene(enc, gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: rDirect.ClearColor(core.RGB(0))}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	srDirect.Device().Submit(enc.Finish())
	srDirect.WaitIdle()
	assertReference(t, gametest.GoldenPath("", "ssr_glossy_floor_disabled"), srDirect.Image())

	// Path 2: caller renders offscreen and still calls RecordPost; it skips SSR and blits unchanged.
	srPost := gpu.NewSoftwareRendererFromConfig(ssrW, ssrH, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth32Float})
	defer srPost.Close()
	dev := srPost.Device()
	rPost, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("NewRenderer post: %v", err)
	}
	defer rPost.Close()
	rt, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label:       "ssr.low.scene",
		Width:       ssrW,
		Height:      ssrH,
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget: %v", err)
	}
	defer rt.Close()
	rPost.SetViewport(ssrW, ssrH)
	if _, err := rPost.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene post: %v", err)
	}
	enc2 := dev.BeginEncoder()
	rPost.RecordScene(enc2, gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{Texture: rt.Color, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: rPost.ClearColor(core.RGB(0))}},
		DepthStencil:     &gpu.DepthStencilAttachment{Texture: rt.Depth, DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1},
	})
	if err := rPost.RecordPost(enc2, rt.Color, rt.Depth, nil); err != nil {
		t.Fatalf("RecordPost with ForQuality(Low): %v", err)
	}
	dev.Submit(enc2.Finish())
	srPost.WaitIdle()
	assertReference(t, gametest.GoldenPath("", "ssr_glossy_floor_disabled"), srPost.Image())
}

func TestSSRRejectsMSAA(t *testing.T) {
	doc, assets := ssrReproDocAndAssets(t, nil)
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	// NewRenderer rejects SampleCount > 1 on a device with MSAA4x.
	sr := gpu.NewSoftwareRendererFromConfig(32, 24, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth32Float, SampleCount: 4})
	defer sr.Close()
	for _, sc := range []int{2, 4} {
		if _, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth32Float,
			SampleCount: sc,
		}); err == nil || !strings.Contains(err.Error(), "SSR requires a single-sampled renderer") {
			t.Errorf("NewRenderer SampleCount=%d error = %v, want single-sampled SSR error", sc, err)
		}
	}

	// Also reject SampleCount > 1 even when the device does not advertise MSAA4x.
	srNoMSAA := gpu.NewSoftwareRendererFromConfig(32, 24, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth32Float, Features: &gpu.Features{}})
	defer srNoMSAA.Close()
	if _, err := scenemodel.NewRenderer(nil, srNoMSAA.Device(), built, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth32Float,
		SampleCount: 4,
	}); err == nil || !strings.Contains(err.Error(), "SSR requires a single-sampled renderer") {
		t.Errorf("NewRenderer on no-MSAA device SampleCount=4 error = %v, want single-sampled SSR error", err)
	}

	// RenderImage rejects MSAA > 1 on both direct and HDR paths.
	for _, hdr := range []bool{false, true} {
		if _, err := scenemodel.RenderImage(doc, assets, scenemodel.RenderImageOptions{
			Width: 32, Height: 24, MSAA: 4, HDR: hdr,
		}); err == nil || !strings.Contains(err.Error(), "SSR requires MSAA=1") {
			t.Errorf("RenderImage HDR=%v MSAA=4 error = %v, want SSR requires MSAA=1", hdr, err)
		}
	}
}

func renderSSRApp(t *testing.T, testOpts ...nsgotest.Option) *image.RGBA {
	t.Helper()
	doc, assets := ssrReproDocAndAssets(t, nil)
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cam, ok := built.ActiveCamera(float32(ssrW) / float32(ssrH))
	if !ok {
		t.Fatal("ActiveCamera returned none")
	}
	var (
		r  *scenemodel.Renderer
		rt *gpu.RenderTarget
	)
	opts := append([]nsgotest.Option{nsgotest.Size(ssrW, ssrH), nsgotest.ManualFrames()}, testOpts...)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return gpu.View(cx, gpu.ViewProps{
			TestID: "ssr-viewport",
			Style:  core.Style{Width: core.Pt(ssrW), Height: core.Pt(ssrH)},
			OnReady: func(dev *gpu.Device) {
				var err error
				colorFmt := dev.SurfaceFormat()
				if colorFmt == gpu.FormatUndefined {
					colorFmt = gpu.FormatRGBA8Unorm
				}
				rt, err = dev.CreateRenderTarget(cx, gpu.RenderTargetDesc{
					Label:       "ssr.view.scene",
					Width:       ssrW,
					Height:      ssrH,
					ColorFormat: colorFmt,
					DepthFormat: gpu.FormatDepth32Float,
				})
				if err != nil {
					t.Fatalf("CreateRenderTarget: %v", err)
				}
				r, err = scenemodel.NewRenderer(cx, dev, built, scenemodel.RendererOptions{
					ColorFormat: colorFmt,
					DepthFormat: gpu.FormatDepth32Float,
				})
				if err != nil {
					t.Fatalf("NewRenderer: %v", err)
				}
				r.SetViewport(ssrW, ssrH)
			},
			OnFrame: func(frame *gpu.Frame) {
				if _, err := r.PrepareScene(cam); err != nil {
					t.Fatalf("PrepareScene: %v", err)
				}
				r.RecordScene(frame, gpu.RenderPassDesc{
					ColorAttachments: []gpu.ColorAttachment{{Texture: rt.Color, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: r.ClearColor(core.RGB(0))}},
					DepthStencil:     &gpu.DepthStencilAttachment{Texture: rt.Depth, DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1},
				})
				if err := r.RecordPost(frame, rt.Color, rt.Depth, nil); err != nil {
					t.Fatalf("RecordPost: %v", err)
				}
				frame.Submit()
			},
		})
	}, opts...)
	app.Advance(16 * time.Millisecond)
	img, err := app.GPUReadPixels("id:ssr-viewport")
	if err != nil {
		t.Fatalf("GPUReadPixels: %v", err)
	}
	return img
}

func TestSSRFullAndNoGPUComputeProfiles(t *testing.T) {
	full1 := renderSSRApp(t)
	full2 := renderSSRApp(t)
	if !bytes.Equal(full1.Pix, full2.Pix) {
		t.Fatal("two full-profile SSR runs differ")
	}
	noCompute1 := renderSSRApp(t, nsgotest.NoGPUCompute())
	noCompute2 := renderSSRApp(t, nsgotest.NoGPUCompute())
	if !bytes.Equal(noCompute1.Pix, noCompute2.Pix) {
		t.Fatal("two NoGPUCompute SSR runs differ")
	}
	if d, x, y := maxChannelDiff(full1, noCompute1); d > 1 {
		t.Errorf("full and NoGPUCompute SSR runs differ by %d at (%d, %d)", d, x, y)
	}
	assertReference(t, gametest.GoldenPath("", "ssr_glossy_floor"), full1)
	assertReference(t, gametest.GoldenPath("", "ssr_glossy_floor"), noCompute1)
}

// ssrNoopPassRecorder satisfies render3d.ShadowPassTarget without software encoder command-buffer allocations so steady-state Go heap allocations in Renderer.RecordPost can be measured directly.
type ssrNoopPassRecorder struct {
	pass gpu.RenderPass
}

func (r *ssrNoopPassRecorder) BeginRenderPass(_ gpu.RenderPassDesc) *gpu.RenderPass {
	return &r.pass
}

func TestSSRViewportResizeAndSteadyStateZeroAllocs(t *testing.T) {
	doc, assets := ssrReproDocAndAssets(t, nil)
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	const w1, h1 = 64, 48
	const w2, h2 = 96, 64
	sr := gpu.NewSoftwareRendererFromConfig(w2, h2, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth32Float})
	defer sr.Close()
	dev := sr.Device()

	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()

	makeTargets := func(w, h uint32) (*gpu.RenderTarget, *gpu.RenderTarget) {
		sceneRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
			Label:       "ssr.resize.scene",
			Width:       w,
			Height:      h,
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth32Float,
		})
		if err != nil {
			t.Fatalf("CreateRenderTarget scene %dx%d: %v", w, h, err)
		}
		dstRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
			Label:       "ssr.resize.dst",
			Width:       w,
			Height:      h,
			ColorFormat: gpu.FormatRGBA8Unorm,
		})
		if err != nil {
			_ = sceneRT.Close()
			t.Fatalf("CreateRenderTarget dst %dx%d: %v", w, h, err)
		}
		return sceneRT, dstRT
	}

	// Render at initial size w1 x h1 and verify steady-state zero allocations.
	scene1, dst1 := makeTargets(w1, h1)
	defer scene1.Close()
	defer dst1.Close()
	cam1, _ := built.ActiveCamera(float32(w1) / float32(h1))
	r.SetViewport(w1, h1)
	if _, err := r.PrepareScene(cam1); err != nil {
		t.Fatalf("PrepareScene w1: %v", err)
	}
	renderOnce := func(sceneRT, dstRT *gpu.RenderTarget) {
		enc := dev.BeginEncoder()
		r.RecordScene(enc, gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{Texture: sceneRT.Color, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: r.ClearColor(core.RGB(0))}},
			DepthStencil:     &gpu.DepthStencilAttachment{Texture: sceneRT.Depth, DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1},
		})
		if err := r.RecordPost(enc, sceneRT.Color, sceneRT.Depth, dstRT.Color); err != nil {
			t.Fatalf("RecordPost: %v", err)
		}
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
	}
	renderOnce(scene1, dst1)

	// Measure steady-state RecordPost allocations at w1 x h1 using a pre-allocated RenderPass recorder.
	var rec ssrNoopPassRecorder
	allocs1 := testing.AllocsPerRun(50, func() {
		if err := r.RecordPost(&rec, scene1.Color, scene1.Depth, dst1.Color); err != nil {
			t.Fatalf("RecordPost steady w1: %v", err)
		}
	})
	if allocs1 != 0 {
		t.Errorf("steady-state RecordPost at %dx%d allocated %v allocs/frame, want 0", w1, h1, allocs1)
	}

	// Resize viewport to w2 x h2 and verify SSR targets resize and reflect cleanly with 0 steady allocs.
	scene2, dst2 := makeTargets(w2, h2)
	defer scene2.Close()
	defer dst2.Close()
	cam2, _ := built.ActiveCamera(float32(w2) / float32(h2))
	r.SetViewport(w2, h2)
	if _, err := r.PrepareScene(cam2); err != nil {
		t.Fatalf("PrepareScene w2: %v", err)
	}
	renderOnce(scene2, dst2)

	// Also render directly to swapchain at w2 x h2 and verify the floor shows reflections.
	encSwap := dev.BeginEncoder()
	r.RecordScene(encSwap, gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{Texture: scene2.Color, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: r.ClearColor(core.RGB(0))}},
		DepthStencil:     &gpu.DepthStencilAttachment{Texture: scene2.Depth, DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1},
	})
	if err := r.RecordPost(encSwap, scene2.Color, scene2.Depth, nil); err != nil {
		t.Fatalf("RecordPost swapchain w2: %v", err)
	}
	dev.Submit(encSwap.Finish())
	sr.WaitIdle()
	resizedOn := image.NewRGBA(sr.Image().Bounds())
	copy(resizedOn.Pix, sr.Image().Pix)

	docOff, assetsOff := ssrReproDocAndAssets(t, nil)
	disabled := false
	docOff.Environment.SSR.Enabled = &disabled
	resizedOff, err := scenemodel.RenderImage(docOff, assetsOff, scenemodel.RenderImageOptions{Width: w2, Height: h2})
	if err != nil {
		t.Fatalf("RenderImage disabled w2: %v", err)
	}
	if maxD, _ := ssrRegionDiff(resizedOn, resizedOff, floorReflectionRect(w2, h2)); maxD < 30 {
		t.Errorf("resized %dx%d floor reflection maxDiff = %d, want >= 30", w2, h2, maxD)
	}

	allocs2 := testing.AllocsPerRun(50, func() {
		if err := r.RecordPost(&rec, scene2.Color, scene2.Depth, nil); err != nil {
			t.Fatalf("RecordPost steady w2: %v", err)
		}
	})
	if allocs2 != 0 {
		t.Errorf("steady-state RecordPost after resize to %dx%d allocated %v allocs/frame, want 0", w2, h2, allocs2)
	}
}

func TestSSRWithHDRPostTargetAndDOF(t *testing.T) {
	const w, h = 96, 64
	docOn, assets := ssrReproDocAndAssets(t, nil)
	docOn.Environment.Adjustments = &sceneformat.ColorAdjustDoc{Brightness: 1.1, Contrast: 1.15, Saturation: 1.0}
	imgHDROn, err := scenemodel.RenderImage(docOn, assets, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage HDR+SSR on: %v", err)
	}

	docOff, assetsOff := ssrReproDocAndAssets(t, nil)
	docOff.Environment.Adjustments = &sceneformat.ColorAdjustDoc{Brightness: 1.1, Contrast: 1.15, Saturation: 1.0}
	disabled := false
	docOff.Environment.SSR.Enabled = &disabled
	imgHDROff, err := scenemodel.RenderImage(docOff, assetsOff, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage HDR+SSR off: %v", err)
	}
	if maxD, _ := ssrRegionDiff(imgHDROn, imgHDROff, floorReflectionRect(w, h)); maxD < 25 {
		t.Errorf("HDR PostTarget SSR floor reflection maxDiff = %d, want >= 25", maxD)
	}

	// SSR combined with camera DoF on both direct and HDR paths.
	for _, hdr := range []bool{false, true} {
		docDOF, aDOF := ssrReproDocAndAssets(t, nil)
		for i := range docDOF.Layers[0].Objects {
			if o := &docDOF.Layers[0].Objects[i]; o.Camera != nil {
				o.Camera.DOF = &sceneformat.DOFDoc{FocusDistance: 4, FocusRange: 1.5, MaxBlur: 3}
			}
		}
		imgDOF, err := scenemodel.RenderImage(docDOF, aDOF, scenemodel.RenderImageOptions{Width: w, Height: h, HDR: hdr})
		if err != nil {
			t.Fatalf("RenderImage SSR+DOF HDR=%v: %v", hdr, err)
		}
		docDOFOff, aDOFOff := ssrReproDocAndAssets(t, nil)
		docDOFOff.Environment.SSR.Enabled = &disabled
		for i := range docDOFOff.Layers[0].Objects {
			if o := &docDOFOff.Layers[0].Objects[i]; o.Camera != nil {
				o.Camera.DOF = &sceneformat.DOFDoc{FocusDistance: 4, FocusRange: 1.5, MaxBlur: 3}
			}
		}
		imgDOFOff, err := scenemodel.RenderImage(docDOFOff, aDOFOff, scenemodel.RenderImageOptions{Width: w, Height: h, HDR: hdr})
		if err != nil {
			t.Fatalf("RenderImage DOF only HDR=%v: %v", hdr, err)
		}
		if maxD, _ := ssrRegionDiff(imgDOF, imgDOFOff, floorReflectionRect(w, h)); maxD < 20 {
			t.Errorf("SSR+DOF HDR=%v floor reflection maxDiff = %d, want >= 20", hdr, maxD)
		}
	}
}

func TestSSRRecordPostValidationAndUnlit(t *testing.T) {
	doc, assets := ssrReproDocAndAssets(t, nil)
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sr := gpu.NewSoftwareRendererFromConfig(32, 24, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth32Float})
	defer sr.Close()
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()
	rt, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label: "val.rt", Width: 32, Height: 24,
		ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget: %v", err)
	}
	defer rt.Close()
	smallRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label: "val.small", Width: 16, Height: 16,
		ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget small: %v", err)
	}
	defer smallRT.Close()

	cam, _ := built.ActiveCamera(32.0 / 24.0)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	enc := dev.BeginEncoder()

	if err := r.RecordPost(nil, rt.Color, rt.Depth, nil); err == nil {
		t.Error("RecordPost(nil target) succeeded, want error")
	}
	if err := r.RecordPost(enc, nil, rt.Depth, nil); err == nil {
		t.Error("RecordPost(nil color) succeeded, want error")
	}
	if err := r.RecordPost(enc, rt.Color, nil, nil); err == nil {
		t.Error("RecordPost(nil depth) succeeded, want error")
	}
	if err := r.RecordPost(enc, rt.Color, rt.Color, nil); err == nil {
		t.Error("RecordPost(non-depth texture as depth) succeeded, want error")
	}
	if err := r.RecordPost(enc, rt.Color, smallRT.Depth, nil); err == nil {
		t.Error("RecordPost(mismatched depth size) succeeded, want error")
	}
	if err := r.RecordPost(enc, rt.Color, rt.Depth, rt.Color); err == nil {
		t.Error("RecordPost(dst == color) succeeded, want error")
	}
	if err := r.RecordPost(enc, rt.Color, rt.Depth, smallRT.Color); err == nil {
		t.Error("RecordPost(mismatched dst size) succeeded, want error")
	}

	// Mutated invalid SSR config (NaN/Inf/negative) must return a clear error.
	saved := built.Environment.SSR
	for name, bad := range map[string]render3d.SSRConfig{
		"nan_cutoff": {RoughnessCutoff: float32(math.NaN()), Near: 0.1, Far: 100},
		"inf_stride": {Stride: float32(math.Inf(1)), Near: 0.1, Far: 100},
		"neg_fade":   {FadeIn: -0.5, Near: 0.1, Far: 100},
	} {
		built.Environment.SSR = bad
		if err := r.RecordPost(enc, rt.Color, rt.Depth, nil); err == nil {
			t.Errorf("RecordPost with invalid config %s succeeded, want error", name)
		}
	}
	built.Environment.SSR = saved

	// Every shading but ShadingLit disables HasSSR(), so reflections never mix into the unlit view or an auxiliary pass's exact values.
	for _, s := range []scenemodel.Shading{scenemodel.ShadingUnlit, scenemodel.ShadingDepth, scenemodel.ShadingNormal, scenemodel.ShadingObjectID} {
		if err := r.SetShading(s); err != nil {
			t.Fatalf("SetShading(%s): %v", s, err)
		}
		if r.HasSSR() {
			t.Errorf("HasSSR() = true in %s, want false", s)
		}
	}
	_ = enc.Finish()

	// Closed renderer refuses RecordPost.
	if err := r.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if r.HasSSR() {
		t.Error("HasSSR() = true after Close, want false")
	}
	encClosed := dev.BeginEncoder()
	if err := r.RecordPost(encClosed, rt.Color, rt.Depth, nil); err == nil {
		t.Error("RecordPost after Close succeeded, want error")
	}
	_ = encClosed.Finish()
}
