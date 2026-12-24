package scenemodel_test

import (
	"image"
	"image/color"
	"math"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func buildBoxScene(t *testing.T, objects []sceneformat.ObjectDoc) *scenemodel.Built {
	t.Helper()
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{
			{Name: "world", Objects: objects},
		},
	}
	s := scene3d.NewScene()
	built, err := scenemodel.Build(doc, s.Root(), nil)
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	return built
}

// compositePremulOver blends premultiplied src over opaque dst background color,
// matching standard Porter-Duff source-over UI compositing.
func compositePremulOver(bg color.RGBA, src *image.RGBA) *image.RGBA {
	b := src.Bounds()
	out := image.NewRGBA(b)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			s := src.RGBAAt(x, y)
			invA := 255 - uint32(s.A)
			r := uint32(s.R) + (uint32(bg.R)*invA+127)/255
			g := uint32(s.G) + (uint32(bg.G)*invA+127)/255
			bl := uint32(s.B) + (uint32(bg.B)*invA+127)/255
			out.SetRGBA(x, y, color.RGBA{
				R: uint8(min(255, r)),
				G: uint8(min(255, g)),
				B: uint8(min(255, bl)),
				A: 255,
			})
		}
	}
	return out
}

func opaqueBounds(img *image.RGBA) (minX, minY, maxX, maxY int, count int) {
	b := img.Bounds()
	minX, minY = b.Max.X, b.Max.Y
	maxX, maxY = b.Min.X-1, b.Min.Y-1
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if img.RGBAAt(x, y).A > 128 {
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
				count++
			}
		}
	}
	return minX, minY, maxX, maxY, count
}

func TestSubViewport3DGoldenTransparentCompositingAndAspectPreservation(t *testing.T) {
	built := buildBoxScene(t, []sceneformat.ObjectDoc{
		{
			ID:   "cube",
			Mesh: "box",
			Tint: "#e04040",
		},
	})
	renderer, err := scenemodel.NewSubViewport3DRenderer(built, scenemodel.SubViewport3DOptions{
		Lights: &render3d.LightRig{
			Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.4, Y: 0.4, Z: 0.4}, Intensity: 1},
			Directional: []render3d.DirectionalLight{{
				Direction: math3d.Vec3{X: -0.3, Y: -0.5, Z: -1},
				Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
				Intensity: 2.5,
			}},
		},
	})
	if err != nil {
		t.Fatalf("NewSubViewport3DRenderer: %v", err)
	}
	defer renderer.Close()

	vp := gamewidget.NewSubViewport3D(renderer)
	vp.Mode = gamewidget.SubViewport3DSoftware
	vp.TransparentBackground = true
	vp.Orbit.Distance = 4
	vp.Orbit.FOVY = math3d.DegToRad(45)

	root := gamewidget.NewRoot(&gamewidget.Panel{
		Background: core.RGB(0x1e3a8a),
		Child:      vp,
	})

	// 1. Render square 64x64 viewport and verify transparent background + lit red cube in center.
	d := core.NewDrawing(nil)
	root.Draw(d, core.Bounds{Size: core.Size{Width: 64, Height: 64}})
	if vp.LastError() != nil {
		t.Fatalf("SubViewport3D LastError: %v", vp.LastError())
	}
	sqImg := vp.CachedImage()
	if sqImg == nil || sqImg.Bounds() != image.Rect(0, 0, 64, 64) {
		t.Fatalf("square CachedImage bounds = %v, want 64x64", sqImg)
	}

	// Verify corner is transparent (alpha == 0) and center is opaque lit red.
	corner := sqImg.RGBAAt(2, 2)
	if corner.A != 0 || corner.R != 0 || corner.G != 0 || corner.B != 0 {
		t.Fatalf("transparent corner pixel = %+v, want {0,0,0,0}", corner)
	}
	center := sqImg.RGBAAt(32, 32)
	if center.A != 255 || int(center.R) <= int(center.G)+30 || int(center.R) <= int(center.B)+30 {
		t.Fatalf("center cube pixel = %+v, want opaque lit red", center)
	}

	// Composite over panel blue (#1e3a8a) and verify corner reveals blue while center stays red.
	panelBlue := color.RGBA{R: 0x1e, G: 0x3a, B: 0x8a, A: 255}
	comp := compositePremulOver(panelBlue, sqImg)
	if got := comp.RGBAAt(2, 2); got != panelBlue {
		t.Fatalf("composited corner = %+v, want panel blue %+v", got, panelBlue)
	}
	if got := comp.RGBAAt(32, 32); got != center {
		t.Fatalf("composited center = %+v, want cube pixel %+v", got, center)
	}

	// Verify square silhouette is roughly 1:1.
	sqMinX, sqMinY, sqMaxX, sqMaxY, sqCount := opaqueBounds(sqImg)
	if sqCount == 0 {
		t.Fatal("square render drew no opaque pixels")
	}
	sqW := float64(sqMaxX - sqMinX + 1)
	sqH := float64(sqMaxY - sqMinY + 1)
	if !(math.Abs(sqW-sqH) <= 2) {
		t.Fatalf("square cube silhouette = %.0fx%.0f, want ~1:1", sqW, sqH)
	}

	// 2. Resize to 2:1 wide viewport (128x64) and verify aspect ratio is preserved (cube stays square in pixels, not stretched 2x!).
	root.Draw(core.NewDrawing(nil), core.Bounds{Size: core.Size{Width: 128, Height: 64}})
	wideImg := vp.CachedImage()
	if wideImg == nil || wideImg.Bounds() != image.Rect(0, 0, 128, 64) {
		t.Fatalf("wide CachedImage bounds = %v, want 128x64", wideImg)
	}
	wMinX, wMinY, wMaxX, wMaxY, wCount := opaqueBounds(wideImg)
	if wCount == 0 {
		t.Fatal("wide render drew no opaque pixels")
	}
	wideW := float64(wMaxX - wMinX + 1)
	wideH := float64(wMaxY - wMinY + 1)
	if !(math.Abs(wideW-wideH) <= 2) {
		t.Fatalf("wide 2:1 viewport stretched cube silhouette to %.0fx%.0f (want square ~%.0fx%.0f)", wideW, wideH, sqW, sqH)
	}
	if !(math.Abs(wideH-sqH) <= 2) {
		t.Fatalf("wide viewport cube height %.0f differs from square height %.0f", wideH, sqH)
	}
	if renderer.LastStats().VisibleItems == 0 {
		t.Fatal("expected non-zero VisibleItems stats")
	}
}

func TestSubViewport3DGoldenTurntableRotationAndMinimapPreset(t *testing.T) {
	// Asymmetric 2-box scene: red box at (-1.5, 0, 0), blue box at (+1.5, 0, 0).
	built := buildBoxScene(t, []sceneformat.ObjectDoc{
		{
			ID:   "red_marker",
			Mesh: "box",
			Tint: "#ef4444",
			X:    -1.5,
		},
		{
			ID:   "blue_marker",
			Mesh: "box",
			Tint: "#3b82f6",
			X:    1.5,
		},
	})
	renderer, err := scenemodel.NewSubViewport3DRenderer(built, scenemodel.SubViewport3DOptions{})
	if err != nil {
		t.Fatalf("NewSubViewport3DRenderer: %v", err)
	}
	defer renderer.Close()

	// 1. Orthographic top-down minimap: red_marker (-X) on left half, blue_marker (+X) on right half.
	vp := gamewidget.NewSubViewport3D(renderer)
	vp.Mode = gamewidget.SubViewport3DSoftware
	vp.TransparentBackground = true
	vp.UseMinimapPreset(math3d.Vec3{}, 8)

	root := gamewidget.NewRoot(vp)
	root.Draw(core.NewDrawing(nil), core.Bounds{Size: core.Size{Width: 64, Height: 64}})
	mm := vp.CachedImage()
	if mm == nil {
		t.Fatalf("minimap CachedImage nil (err=%v)", vp.LastError())
	}
	var leftRed, rightBlue int
	for y := range 64 {
		for x := range 64 {
			c := mm.RGBAAt(x, y)
			if c.A < 128 {
				continue
			}
			if x < 32 && int(c.R) > int(c.B)+40 {
				leftRed++
			}
			if x >= 32 && int(c.B) > int(c.R)+40 {
				rightBlue++
			}
		}
	}
	if leftRed == 0 || rightBlue == 0 {
		t.Fatalf("minimap expected red on left (%d px) and blue on right (%d px)", leftRed, rightBlue)
	}

	// 2. Switch to turntable perspective, drag horizontally ~180 deg, verify left/right markers swap!
	vp.Preset = gamewidget.SubViewport3DPresetTurntable
	vp.Interaction = gamewidget.SubViewport3DInteractionTurntable
	vp.Orbit.Yaw = 0
	vp.Orbit.Pitch = 0.2
	vp.Orbit.Distance = 6
	vp.Orbit.DragSensitivity = 0.05
	vp.Invalidate()

	root.Draw(core.NewDrawing(nil), core.Bounds{Size: core.Size{Width: 64, Height: 64}})
	beforeImg := vp.CachedImage()

	countSideColors := func(img *image.RGBA) (leftRed, rightBlue, leftBlue, rightRed int) {
		for y := range 64 {
			for x := range 64 {
				c := img.RGBAAt(x, y)
				if c.A < 128 {
					continue
				}
				isRed := int(c.R) > int(c.B)+40
				isBlue := int(c.B) > int(c.R)+40
				if x < 32 {
					if isRed {
						leftRed++
					}
					if isBlue {
						leftBlue++
					}
				} else {
					if isBlue {
						rightBlue++
					}
					if isRed {
						rightRed++
					}
				}
			}
		}
		return
	}
	bLR, bRB, bLB, bRR := countSideColors(beforeImg)
	if bLR == 0 || bRB == 0 || bLB != 0 || bRR != 0 {
		t.Fatalf("before drag expected red left (%d) and blue right (%d), got leftBlue=%d rightRed=%d", bLR, bRB, bLB, bRR)
	}

	// Drag across ~63 points at 0.05 rad/pt => ~pi radians (180 degrees).
	root.OnPointerDown(core.Point{X: 32, Y: 32})
	root.OnPointerMove(core.Point{X: 95, Y: 32})
	root.OnPointerUp(core.Point{X: 95, Y: 32})
	root.Draw(core.NewDrawing(nil), core.Bounds{Size: core.Size{Width: 64, Height: 64}})
	afterImg := vp.CachedImage()

	aLR, aRB, aLB, aRR := countSideColors(afterImg)
	if aLB == 0 || aRR == 0 || aLR != 0 || aRB != 0 {
		t.Fatalf("after ~180 deg drag expected markers swapped (blue left=%d, red right=%d), got leftRed=%d rightBlue=%d", aLB, aRR, aLR, aRB)
	}
}

func TestScreenViewports3DLoadsSceneFromYAML(t *testing.T) {
	fsys := fstest.MapFS{
		"scenes/item.scene.yaml": &fstest.MapFile{Data: []byte(`version: 4
layers:
  - name: main
    objects:
      - id: gem
        mesh: sphere
        tint: "#22c55e"
`)},
		"screens/inspect.screen.yaml": &fstest.MapFile{Data: []byte(`version: 1
name: inspect
designWidth: 320
designHeight: 180
nodes:
  - id: preview
    type: viewport3d
    anchor: center
    width: 80
    height: 80
    scene: scenes/item.scene.yaml
    camera:
      preset: turntable
      distance: 3.5
      fov: 45
    renderMode: software
    interaction: turntable
    transparentBackground: true
    msaa: 4
`)},
	}

	doc, err := gamewidget.LoadScreenFS(fsys, "screens/inspect.screen.yaml")
	if err != nil {
		t.Fatalf("LoadScreenFS: %v", err)
	}
	builtScreen, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
		Viewports3D: scenemodel.ScreenViewports3D(fsys, nil, scenemodel.SubViewport3DOptions{}),
	})
	if err != nil {
		t.Fatalf("BuildScreen: %v", err)
	}
	vp := builtScreen.Widget("preview").(*gamewidget.SubViewport3D)
	defer vp.Close()

	builtScreen.Root.Draw(core.NewDrawing(nil), core.Bounds{Size: core.Size{Width: 320, Height: 180}})
	if vp.LastError() != nil {
		t.Fatalf("SubViewport3D LastError: %v", vp.LastError())
	}
	img := vp.CachedImage()
	if img == nil || img.Bounds() != image.Rect(0, 0, 80, 80) {
		t.Fatalf("loaded screen viewport image = %v, want 80x80", img)
	}
	center := img.RGBAAt(40, 40)
	if center.A != 255 || int(center.G) <= int(center.R)+20 || int(center.G) <= int(center.B)+20 {
		t.Fatalf("center green sphere pixel = %+v, want opaque lit green", center)
	}
	if corner := img.RGBAAt(1, 1); corner.A != 0 {
		t.Fatalf("transparent corner pixel = %+v, want alpha 0", corner)
	}
}

func TestNewSceneSubViewport3DRendererDirectScene3D(t *testing.T) {
	s := scene3d.NewScene()
	node := scene3d.NewNode("crystal")
	mesh, err := scenemodel.PrimitiveMesh("box")
	if err != nil {
		t.Fatalf("PrimitiveMesh: %v", err)
	}
	drawable := &scenemodel.Drawable{
		Node:   node,
		Object: "crystal",
		Parts: []scenemodel.Part{{
			MeshID: 1,
			Mesh:   mesh,
			Material: scenemodel.Material{
				BaseColor: math3d.Vec4{X: 0.9, Y: 0.7, Z: 0.1, W: 1},
				Roughness: 0.5,
			},
		}},
	}
	r, err := scenemodel.NewSceneSubViewport3DRenderer(s, []*scenemodel.Drawable{drawable}, scenemodel.SubViewport3DOptions{})
	if err != nil {
		t.Fatalf("NewSceneSubViewport3DRenderer: %v", err)
	}
	defer r.Close()

	vp := gamewidget.NewSubViewport3D(r)
	vp.Scene = s
	vp.Mode = gamewidget.SubViewport3DSoftware
	vp.TransparentBackground = true
	vp.Orbit.Distance = 4

	root := gamewidget.NewRoot(vp)
	root.DevicePixelRatio = 2
	root.Draw(core.NewDrawing(nil), core.Bounds{Size: core.Size{Width: 48, Height: 48}})
	if vp.LastError() != nil {
		t.Fatalf("LastError: %v", vp.LastError())
	}
	img := vp.CachedImage()
	if img == nil || img.Bounds() != image.Rect(0, 0, 96, 96) {
		t.Fatalf("DPR=2 direct scene3d image = %v, want 96x96", img)
	}
	if center := img.RGBAAt(48, 48); center.A != 255 {
		t.Fatalf("center pixel = %+v, want opaque geometry", center)
	}
}

func TestSubViewport3DMSAATwoAndSSRSampleClamp(t *testing.T) {
	built := buildBoxScene(t, []sceneformat.ObjectDoc{
		{ID: "cube", Mesh: "box", Tint: "#f97316"},
	})
	r, err := scenemodel.NewSubViewport3DRenderer(built, scenemodel.SubViewport3DOptions{})
	if err != nil {
		t.Fatalf("NewSubViewport3DRenderer: %v", err)
	}
	defer r.Close()

	if got := r.ClampSampleCount(2); got != 4 {
		t.Fatalf("ClampSampleCount(2) = %d, want 4", got)
	}
	vp := gamewidget.NewSubViewport3D(r)
	vp.Mode = gamewidget.SubViewport3DSoftware
	vp.TransparentBackground = true
	vp.MSAA = 2
	vp.Orbit.Distance = 4
	root := gamewidget.NewRoot(vp)
	root.Draw(core.NewDrawing(nil), core.Bounds{Size: core.Size{Width: 48, Height: 48}})
	if vp.LastError() != nil {
		t.Fatalf("MSAA=2 software render failed: %v", vp.LastError())
	}
	if img := vp.CachedImage(); img == nil || img.RGBAAt(24, 24).A != 255 {
		t.Fatalf("MSAA=2 render did not draw cube: %v", img)
	}

	// SSR scene must clamp sample count to 1 so swapchain and pipeline match.
	ssrBuilt := buildBoxScene(t, []sceneformat.ObjectDoc{
		{ID: "cube", Mesh: "box", Tint: "#38bdf8"},
	})
	ssrBuilt.Environment.HasSSR = true
	ssrR, err := scenemodel.NewSubViewport3DRenderer(ssrBuilt, scenemodel.SubViewport3DOptions{})
	if err != nil {
		t.Fatalf("NewSubViewport3DRenderer SSR: %v", err)
	}
	defer ssrR.Close()
	if got := ssrR.ClampSampleCount(4); got != 1 {
		t.Fatalf("SSR ClampSampleCount(4) = %d, want 1", got)
	}
	vpSSR := gamewidget.NewSubViewport3D(ssrR)
	vpSSR.Mode = gamewidget.SubViewport3DSoftware
	vpSSR.MSAA = 4
	vpSSR.Orbit.Distance = 4
	ssrRoot := gamewidget.NewRoot(vpSSR)
	ssrRoot.Draw(core.NewDrawing(nil), core.Bounds{Size: core.Size{Width: 48, Height: 48}})
	if vpSSR.LastError() != nil {
		t.Fatalf("SSR software render with MSAA=4 failed: %v", vpSSR.LastError())
	}
}

func TestSubViewport3DOpaqueBackgroundClearColorSoftware(t *testing.T) {
	built := buildBoxScene(t, []sceneformat.ObjectDoc{
		{ID: "cube", Mesh: "box", Tint: "#ffffff"},
	})
	r, err := scenemodel.NewSubViewport3DRenderer(built, scenemodel.SubViewport3DOptions{})
	if err != nil {
		t.Fatalf("NewSubViewport3DRenderer: %v", err)
	}
	defer r.Close()

	vp := gamewidget.NewSubViewport3D(r)
	vp.Mode = gamewidget.SubViewport3DSoftware
	vp.TransparentBackground = false
	vp.Background = core.RGB(0x224466)
	vp.Orbit.Distance = 5
	root := gamewidget.NewRoot(vp)
	root.Draw(core.NewDrawing(nil), core.Bounds{Size: core.Size{Width: 64, Height: 64}})
	if vp.LastError() != nil {
		t.Fatalf("opaque Background draw error: %v", vp.LastError())
	}
	corner := vp.CachedImage().RGBAAt(2, 2)
	if corner.A != 255 || absDiffU8(corner.R, 0x22) > 2 || absDiffU8(corner.G, 0x44) > 2 || absDiffU8(corner.B, 0x66) > 2 {
		t.Fatalf("opaque background corner = %+v, want ~{0x22, 0x44, 0x66, 255}", corner)
	}

	// Changing Background must invalidate cached SW renderer key and update clear color.
	vp.Background = core.RGB(0x664422)
	vp.Invalidate()
	root.Draw(core.NewDrawing(nil), core.Bounds{Size: core.Size{Width: 64, Height: 64}})
	corner2 := vp.CachedImage().RGBAAt(2, 2)
	if corner2.A != 255 || absDiffU8(corner2.R, 0x66) > 2 || absDiffU8(corner2.G, 0x44) > 2 || absDiffU8(corner2.B, 0x22) > 2 {
		t.Fatalf("updated opaque background corner = %+v, want ~{0x66, 0x44, 0x22, 255}", corner2)
	}
}

func absDiffU8(a, b uint8) uint8 {
	if a > b {
		return a - b
	}
	return b - a
}

// TestSubViewport3DRenderGPUUsesSurfaceSampleCount draws into swapchains whose sample count differs from the requested MSAA: the pipelines must follow the swapchain, or the pass refuses them and the view keeps its clear color.
func TestSubViewport3DRenderGPUUsesSurfaceSampleCount(t *testing.T) {
	const size = 48
	clearColor := core.RGB(0x224466)
	for _, tc := range []struct {
		name               string
		swapchain, request int
	}{
		{"4x swapchain, single-sampled request", 4, 1},
		{"single-sampled swapchain, 4x request", 1, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			built := buildBoxScene(t, []sceneformat.ObjectDoc{{ID: "cube", Mesh: "box", Tint: "#ffffff"}})
			r, err := scenemodel.NewSubViewport3DRenderer(built, scenemodel.SubViewport3DOptions{})
			if err != nil {
				t.Fatalf("NewSubViewport3DRenderer: %v", err)
			}
			defer r.Close()
			orbit := gamewidget.NewSubViewport3D(nil)
			orbit.Orbit.Distance = 5
			cam := orbit.EffectiveCamera(1)

			var surfaceSamples int
			var renderErr error
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				return gpu.View(cx, gpu.ViewProps{
					TestID:      "subviewport3d-samples",
					Style:       core.Style{Width: core.Pt(size), Height: core.Pt(size)},
					DepthFormat: gpu.FormatDepth32Float,
					SampleCount: tc.swapchain,
					OnReady:     func(dev *gpu.Device) { surfaceSamples = dev.SurfaceSampleCount() },
					OnFrame: func(frame *gpu.Frame) {
						w, h := frame.Size()
						renderErr = r.RenderGPU(frame.Device(), frame, gamewidget.SubViewport3DRenderConfig{Width: w, Height: h, Camera: cam, ClearColor: clearColor, MSAA: tc.request})
						frame.Submit()
					},
				})
			}, nsgotest.Size(size, size), nsgotest.ManualFrames())
			app.Advance(16 * time.Millisecond)
			if surfaceSamples != tc.swapchain {
				t.Skipf("the test device resolved a %dx swapchain to %dx", tc.swapchain, surfaceSamples)
			}
			if renderErr != nil {
				t.Fatalf("RenderGPU: %v", renderErr)
			}
			img, err := app.GPUReadPixels("id:subviewport3d-samples")
			if err != nil {
				t.Fatalf("GPUReadPixels: %v", err)
			}
			b := img.Bounds()
			px := img.RGBAAt(b.Min.X+b.Dx()/2, b.Min.Y+b.Dy()/2)
			if absDiffU8(px.R, 0x22) <= 8 && absDiffU8(px.G, 0x44) <= 8 && absDiffU8(px.B, 0x66) <= 8 {
				t.Fatalf("center pixel %+v is the clear color: the cube was not drawn", px)
			}
		})
	}
}

func TestSubViewport3DRendererCloseAndLightRigCloning(t *testing.T) {
	built := buildBoxScene(t, []sceneformat.ObjectDoc{
		{ID: "cube", Mesh: "box", Tint: "#ffffff"},
	})
	callerRig := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.05, Y: 0.05, Z: 0.05}, Intensity: 1},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: 0, Y: 0, Z: -1},
			Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity: 3.0,
		}},
	}
	r, err := scenemodel.NewSubViewport3DRenderer(built, scenemodel.SubViewport3DOptions{Lights: &callerRig})
	if err != nil {
		t.Fatalf("NewSubViewport3DRenderer: %v", err)
	}
	// Mutating caller's Directional slice after construction must not affect renderer's internal lights.
	callerRig.Directional[0].Intensity = 0
	cam := gamewidget.NewSubViewport3D(nil).EffectiveCamera(1)
	img, err := r.RenderRGBA(gamewidget.SubViewport3DRenderConfig{Width: 32, Height: 32, Camera: cam})
	if err != nil {
		t.Fatalf("RenderRGBA: %v", err)
	}
	if px := img.RGBAAt(16, 16); px.R < 150 {
		t.Fatalf("mutating caller LightRig slice darkened cube to %+v, want bright lit pixel", px)
	}

	// Same deep-clone guarantee for SetLights.
	rig2 := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.05, Y: 0.05, Z: 0.05}, Intensity: 1},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: 0, Y: 0, Z: -1},
			Color:     math3d.Vec3{X: 1, Y: 0.2, Z: 0.2},
			Intensity: 3.0,
		}},
	}
	r.SetLights(&rig2)
	rig2.Directional[0].Intensity = 0
	img2, err := r.RenderRGBA(gamewidget.SubViewport3DRenderConfig{Width: 32, Height: 32, Camera: cam})
	if err != nil {
		t.Fatalf("RenderRGBA after SetLights: %v", err)
	}
	if px := img2.RGBAAt(16, 16); int(px.R) <= int(px.B)+40 {
		t.Fatalf("mutating caller LightRig slice after SetLights affected pixel: %+v", px)
	}

	// Close must prevent any further RenderRGBA, RenderGPU, or SetBuilt calls.
	r.Close()
	if _, err := r.RenderRGBA(gamewidget.SubViewport3DRenderConfig{Width: 32, Height: 32, Camera: cam}); err == nil {
		t.Fatal("RenderRGBA after Close() should return error")
	}
	if err := r.RenderGPU(&gpu.Device{}, &gpu.Frame{}, gamewidget.SubViewport3DRenderConfig{Width: 32, Height: 32, Camera: cam}); err == nil {
		t.Fatal("RenderGPU after Close() should return error")
	}
	if err := r.SetBuilt(built); err == nil {
		t.Fatal("SetBuilt after Close() should return error")
	}
}

func TestSubViewport3DConstructorsAndScreenViewports3DErrors(t *testing.T) {
	if _, err := scenemodel.NewSubViewport3DRenderer(nil, scenemodel.SubViewport3DOptions{}); err == nil {
		t.Fatal("NewSubViewport3DRenderer(nil) should return error")
	}
	if _, err := scenemodel.NewSceneSubViewport3DRenderer(nil, nil, scenemodel.SubViewport3DOptions{}); err == nil {
		t.Fatal("NewSceneSubViewport3DRenderer(nil) should return error")
	}

	// Mutating caller's drawables slice after NewSceneSubViewport3DRenderer must not affect built.Drawables.
	s := scene3d.NewScene()
	mesh, err := scenemodel.PrimitiveMesh("box")
	if err != nil {
		t.Fatalf("PrimitiveMesh: %v", err)
	}
	drawables := []*scenemodel.Drawable{{
		Node:   scene3d.NewNode("box"),
		Object: "box",
		Parts:  []scenemodel.Part{{MeshID: 1, Mesh: mesh}},
	}}
	sr, err := scenemodel.NewSceneSubViewport3DRenderer(s, drawables, scenemodel.SubViewport3DOptions{})
	if err != nil {
		t.Fatalf("NewSceneSubViewport3DRenderer: %v", err)
	}
	defer sr.Close()
	drawables[0] = nil
	if len(sr.Built().Drawables) != 1 || sr.Built().Drawables[0] == nil {
		t.Fatal("NewSceneSubViewport3DRenderer did not clone drawables slice")
	}

	// ScreenViewports3D error paths and empty-scene pass-through.
	emptyResolver := scenemodel.ScreenViewports3D(nil, nil, scenemodel.SubViewport3DOptions{})
	if got, err := emptyResolver(gamewidget.ScreenNodeDoc{ID: "vp"}); err != nil || got != nil {
		t.Fatalf("empty scene path = (%v, %v), want (nil, nil)", got, err)
	}
	if _, err := emptyResolver(gamewidget.ScreenNodeDoc{ID: "vp", Scene: "scenes/a.scene.yaml"}); err == nil {
		t.Fatal("nil fsys with non-empty scene should return error")
	}

	fsys := fstest.MapFS{
		"scenes/bad.scene.yaml": &fstest.MapFile{Data: []byte("version: 999\nunknown: true\n")},
	}
	resolver := scenemodel.ScreenViewports3D(fsys, nil, scenemodel.SubViewport3DOptions{})
	if _, err := resolver(gamewidget.ScreenNodeDoc{ID: "vp", Scene: "scenes/missing.scene.yaml"}); err == nil {
		t.Fatal("missing scene path should return error")
	}
	if _, err := resolver(gamewidget.ScreenNodeDoc{ID: "vp", Scene: "scenes/bad.scene.yaml"}); err == nil {
		t.Fatal("invalid scene YAML should return error")
	}
}
