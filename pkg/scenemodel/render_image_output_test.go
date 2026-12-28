package scenemodel_test

import (
	"bytes"
	"image"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

// assertTransparentBackground checks that every pixel of transparent is either transparent black or the opaque render's pixel with alpha 255, and that both kinds occur.
func assertTransparentBackground(t *testing.T, opaque, transparent *image.RGBA) {
	t.Helper()
	if opaque.Bounds() != transparent.Bounds() {
		t.Fatalf("bounds = %v, want %v", transparent.Bounds(), opaque.Bounds())
	}
	clear, drawn := 0, 0
	b := transparent.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			got := transparent.RGBAAt(x, y)
			switch got.A {
			case 0:
				if got.R != 0 || got.G != 0 || got.B != 0 {
					t.Fatalf("pixel (%d,%d) = %v, want transparent black", x, y, got)
				}
				clear++
			case 255:
				if want := opaque.RGBAAt(x, y); got != want {
					t.Fatalf("geometry pixel (%d,%d) = %v, want the opaque render's %v", x, y, got, want)
				}
				drawn++
			default:
				t.Fatalf("pixel (%d,%d) = %v, want alpha 0 or 255", x, y, got)
			}
		}
	}
	if clear == 0 || drawn == 0 {
		t.Fatalf("background pixels = %d, geometry pixels = %d, want both", clear, drawn)
	}
}

func TestRenderImageTransparentBackground(t *testing.T) {
	const w, h = 32, 24
	for _, hdr := range []bool{false, true} {
		opts := scenemodel.RenderImageOptions{Width: w, Height: h, HDR: hdr}
		opaque, err := scenemodel.RenderImage(renderImageDoc(false), nil, opts)
		if err != nil {
			t.Fatalf("RenderImage hdr=%v: %v", hdr, err)
		}
		opts.TransparentBackground = true
		transparent, err := scenemodel.RenderImage(renderImageDoc(false), nil, opts)
		if err != nil {
			t.Fatalf("RenderImage transparent hdr=%v: %v", hdr, err)
		}
		if c := transparent.RGBAAt(0, 0); c.A != 0 {
			t.Fatalf("hdr=%v top-left sky pixel = %v, want alpha 0", hdr, c)
		}
		assertTransparentBackground(t, opaque, transparent)
		if !hdr {
			assertReference(t, gametest.GoldenPath("", "transparent_background"), transparent)
		}
	}
}

func TestRenderImageTransparentBackgroundSkipsSky(t *testing.T) {
	const w, h = 32, 24
	doc := renderImageDoc(false)
	doc.Environment.Sky = &sceneformat.SkyDoc{Kind: sceneformat.SkyGradient, Zenith: "#1040a0", Horizon: "#a0c0ff"}
	opts := scenemodel.RenderImageOptions{Width: w, Height: h}
	opaque, err := scenemodel.RenderImage(doc, nil, opts)
	if err != nil {
		t.Fatalf("RenderImage: %v", err)
	}
	if c := opaque.RGBAAt(0, 0); c.R == 0 && c.G == 0 && c.B == 0 {
		t.Fatalf("opaque top-left pixel = %v, want the gradient sky", c)
	}
	opts.TransparentBackground = true
	transparent, err := scenemodel.RenderImage(doc, nil, opts)
	if err != nil {
		t.Fatalf("RenderImage transparent: %v", err)
	}
	assertTransparentBackground(t, opaque, transparent)
}

func withAntialiasing(mode string) *sceneformat.SceneDoc {
	doc := renderImageDoc(false)
	doc.Environment.Antialiasing = mode
	return doc
}

func TestRenderImageAppliesSceneFXAA(t *testing.T) {
	const w, h = 48, 32
	opts := scenemodel.RenderImageOptions{Width: w, Height: h}
	none, err := scenemodel.RenderImage(withAntialiasing("none"), nil, opts)
	if err != nil {
		t.Fatalf("RenderImage none: %v", err)
	}
	unset, err := scenemodel.RenderImage(renderImageDoc(false), nil, opts)
	if err != nil {
		t.Fatalf("RenderImage unset: %v", err)
	}
	if !bytes.Equal(none.Pix, unset.Pix) {
		t.Fatal("antialiasing: none differs from a scene without antialiasing")
	}
	fxaa, err := scenemodel.RenderImage(withAntialiasing("fxaa"), nil, opts)
	if err != nil {
		t.Fatalf("RenderImage fxaa: %v", err)
	}
	want := render3d.ApplyFXAA(none, render3d.DefaultFXAAOptions())
	if !bytes.Equal(fxaa.Pix, want.Pix) {
		t.Fatal("antialiasing: fxaa differs from render3d.ApplyFXAA over the antialiasing: none render")
	}
	if bytes.Equal(fxaa.Pix, none.Pix) {
		t.Fatal("antialiasing: fxaa left every pixel unchanged")
	}
	// The option overrides the scene's mode both ways.
	off := render3d.AANone
	overridden, err := scenemodel.RenderImage(withAntialiasing("fxaa"), nil, scenemodel.RenderImageOptions{Width: w, Height: h, Antialiasing: &off})
	if err != nil {
		t.Fatalf("RenderImage fxaa overridden: %v", err)
	}
	if !bytes.Equal(overridden.Pix, none.Pix) {
		t.Fatal("Antialiasing AANone did not override the scene's fxaa")
	}
	on := render3d.AAFXAA
	forced, err := scenemodel.RenderImage(renderImageDoc(false), nil, scenemodel.RenderImageOptions{Width: w, Height: h, Antialiasing: &on})
	if err != nil {
		t.Fatalf("RenderImage forced fxaa: %v", err)
	}
	if !bytes.Equal(forced.Pix, want.Pix) {
		t.Fatal("Antialiasing AAFXAA differs from the scene's fxaa")
	}
}

func TestRenderImageTakesSceneMSAA(t *testing.T) {
	const w, h = 48, 32
	msaa, err := scenemodel.RenderImage(withAntialiasing("msaa4x"), nil, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage msaa4x: %v", err)
	}
	want, err := scenemodel.RenderImage(renderImageDoc(false), nil, scenemodel.RenderImageOptions{Width: w, Height: h, MSAA: 4})
	if err != nil {
		t.Fatalf("RenderImage MSAA 4: %v", err)
	}
	if !bytes.Equal(msaa.Pix, want.Pix) {
		t.Fatal("antialiasing: msaa4x differs from MSAA 4")
	}
	explicit, err := scenemodel.RenderImage(withAntialiasing("msaa4x"), nil, scenemodel.RenderImageOptions{Width: w, Height: h, MSAA: 1})
	if err != nil {
		t.Fatalf("RenderImage msaa4x with MSAA 1: %v", err)
	}
	single, err := scenemodel.RenderImage(renderImageDoc(false), nil, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage: %v", err)
	}
	if !bytes.Equal(explicit.Pix, single.Pix) {
		t.Fatal("an explicit MSAA 1 did not override the scene's msaa4x")
	}
	// SSR needs a single-sampled target, so the scene's MSAA falls back to 1 instead of failing.
	ssr := withAntialiasing("msaa2x")
	ssr.Environment.SSR = &sceneformat.SSRDoc{}
	if _, err := scenemodel.RenderImage(ssr, nil, scenemodel.RenderImageOptions{Width: w, Height: h}); err != nil {
		t.Fatalf("RenderImage SSR with msaa2x: %v", err)
	}
}

func TestImageRendererRenderLinearMatchesToneMap(t *testing.T) {
	const w, h = 32, 24
	doc := renderImageDoc(false)
	doc.Layers[0].Objects[0].Light.Intensity = sceneformat.Float32(8)
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	ir, err := scenemodel.NewImageRenderer(built, scenemodel.RenderImageOptions{Width: w, Height: h, HDR: true})
	if err != nil {
		t.Fatalf("NewImageRenderer: %v", err)
	}
	defer ir.Close()
	display, err := ir.RenderSceneCamera()
	if err != nil {
		t.Fatalf("RenderSceneCamera: %v", err)
	}
	lin, err := ir.RenderSceneCameraLinear()
	if err != nil {
		t.Fatalf("RenderSceneCameraLinear: %v", err)
	}
	if lin.Width != w || lin.Height != h || len(lin.RGBA) != w*h {
		t.Fatalf("linear image = %dx%d with %d pixels, want %dx%d", lin.Width, lin.Height, len(lin.RGBA), w, h)
	}
	toByte := func(v float32) int {
		return int(min(max(v, 0), 1)*255 + 0.5)
	}
	brightest := float32(0)
	for y := range h {
		for x := range w {
			p := lin.At(x, y)
			brightest = max(brightest, p[0], p[1], p[2])
			mapped := render3d.ApplyToneMap(math3d.Vec3{X: p[0], Y: p[1], Z: p[2]}, built.Environment.ToneMap)
			want := display.RGBAAt(x, y)
			for c, pair := range [3][2]int{{toByte(mapped.X), int(want.R)}, {toByte(mapped.Y), int(want.G)}, {toByte(mapped.Z), int(want.B)}} {
				if d := pair[0] - pair[1]; d > 1 || d < -1 {
					t.Fatalf("pixel (%d,%d) channel %d: tone-mapped linear %d, RGBA8 %d (linear %v)", x, y, c, pair[0], pair[1], p)
				}
			}
			if p[3] != 1 {
				t.Fatalf("pixel (%d,%d) linear alpha = %v, want 1", x, y, p[3])
			}
		}
	}
	if !(brightest > 1) {
		t.Fatalf("brightest linear channel = %v, want HDR values above 1", brightest)
	}

	direct, err := scenemodel.NewImageRenderer(built, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("NewImageRenderer direct: %v", err)
	}
	defer direct.Close()
	if _, err := direct.RenderSceneCameraLinear(); err == nil || !strings.Contains(err.Error(), "HDR path") {
		t.Fatalf("direct-path linear readback error = %v, want one naming the HDR path", err)
	}
}

func TestImageRendererLastStatsMatchesPrepareScene(t *testing.T) {
	const w, h = 32, 24
	doc := renderImageDoc(false)
	// A box behind the camera is culled.
	doc.Layers[0].Objects = append(doc.Layers[0].Objects, sceneformat.ObjectDoc{ID: "behind", Y: 3, PosZ: 20, Mesh: sceneformat.MeshBox})
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	ir, err := scenemodel.NewImageRenderer(built, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("NewImageRenderer: %v", err)
	}
	defer ir.Close()
	if s := ir.LastStats(); s.TotalItems != 0 || s.VisibleItems != 0 {
		t.Fatalf("LastStats before a frame = %+v, want zero", s)
	}
	cam, ok := built.ActiveCamera(float32(w) / h)
	if !ok {
		t.Fatal("ActiveCamera returned none")
	}
	if _, err := ir.Render(cam); err != nil {
		t.Fatalf("Render: %v", err)
	}
	got := ir.LastStats()

	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer sr.Close()
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()
	r.SetViewport(w, h)
	want, err := r.PrepareScene(cam)
	if err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	if got.CulledItems != want.CulledItems || got.VisibleItems != want.VisibleItems || got.TotalItems != want.TotalItems || got.TotalDrawCalls != want.TotalDrawCalls || got.Triangles != want.Triangles {
		t.Fatalf("LastStats = %+v, want PrepareScene's %+v", got, want)
	}
	if got.CulledItems == 0 || got.VisibleItems == 0 {
		t.Fatalf("LastStats culled %d, visible %d, want both", got.CulledItems, got.VisibleItems)
	}
}
