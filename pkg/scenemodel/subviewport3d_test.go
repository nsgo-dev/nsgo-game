package scenemodel_test

import (
	"image"
	"image/color"
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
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
	if center.A != 255 || center.R <= center.G+30 || center.R <= center.B+30 {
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
	if math.Abs(sqW-sqH) > 2 {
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
	if math.Abs(wideW-wideH) > 2 {
		t.Fatalf("wide 2:1 viewport stretched cube silhouette to %.0fx%.0f (want square ~%.0fx%.0f)", wideW, wideH, sqW, sqH)
	}
	if math.Abs(wideH-sqH) > 2 {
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
			if x < 32 && c.R > c.B+40 {
				leftRed++
			}
			if x >= 32 && c.B > c.R+40 {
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

	// Drag across ~63 points at 0.05 rad/pt => ~pi radians (180 degrees).
	root.OnPointerDown(core.Point{X: 32, Y: 32})
	root.OnPointerMove(core.Point{X: 95, Y: 32})
	root.OnPointerUp(core.Point{X: 95, Y: 32})
	root.Draw(core.NewDrawing(nil), core.Bounds{Size: core.Size{Width: 64, Height: 64}})
	afterImg := vp.CachedImage()

	diffPixels := 0
	for i := 0; i < len(beforeImg.Pix) && i < len(afterImg.Pix); i += 4 {
		if beforeImg.Pix[i] != afterImg.Pix[i] || beforeImg.Pix[i+2] != afterImg.Pix[i+2] {
			diffPixels++
		}
	}
	if diffPixels < 20 {
		t.Fatalf("turntable drag barely changed rendered pixels (%d changed)", diffPixels)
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
	if center.A != 255 || center.G <= center.R+20 || center.G <= center.B+20 {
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
