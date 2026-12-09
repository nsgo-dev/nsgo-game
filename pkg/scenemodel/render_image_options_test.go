package scenemodel_test

import (
	"image"
	"math"
	"testing"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
)

// floatingBoxDoc is renderImageDoc without the floor, so the sky shows around the box, with the given environment antialiasing, and a raised exposure when exposed is set.
func floatingBoxDoc(aa string, exposed bool) *sceneformat.SceneDoc {
	doc := renderImageDoc(false)
	objs := doc.Layers[0].Objects[:0]
	for _, o := range doc.Layers[0].Objects {
		if o.ID != "floor" {
			objs = append(objs, o)
		}
	}
	doc.Layers[0].Objects = objs
	doc.Environment.Antialiasing = aa
	if exposed {
		doc.Environment.Exposure = sceneformat.Float32(1.2)
	}
	return doc
}

func renderOpts(t *testing.T, doc *sceneformat.SceneDoc, opts scenemodel.RenderImageOptions) *image.RGBA {
	t.Helper()
	if opts.Width == 0 {
		opts.Width, opts.Height = 64, 48
	}
	img, err := scenemodel.RenderImage(doc, nil, opts)
	if err != nil {
		t.Fatalf("RenderImage(%+v): %v", opts, err)
	}
	return img
}

// TestRenderImageTransparentBackground checks that TransparentBackground leaves alpha 0 where nothing draws and keeps the opaque render's pixels where the box draws, on the direct and HDR paths (#3673).
func TestRenderImageTransparentBackground(t *testing.T) {
	for _, hdr := range []bool{false, true} {
		doc := floatingBoxDoc("", false)
		opaque := renderOpts(t, doc, scenemodel.RenderImageOptions{HDR: hdr})
		clear := renderOpts(t, doc, scenemodel.RenderImageOptions{HDR: hdr, TransparentBackground: true})
		var empty, solid int
		for i := 0; i < len(clear.Pix); i += 4 {
			switch a := clear.Pix[i+3]; a {
			case 0:
				empty++
				if clear.Pix[i] != 0 || clear.Pix[i+1] != 0 || clear.Pix[i+2] != 0 {
					t.Fatalf("hdr=%v: empty pixel %d = %v, want transparent black", hdr, i/4, clear.Pix[i:i+4])
				}
			case 255:
				solid++
				for c := range 3 {
					if d := int(clear.Pix[i+c]) - int(opaque.Pix[i+c]); d < -1 || d > 1 {
						t.Fatalf("hdr=%v: box pixel %d = %v, opaque render %v", hdr, i/4, clear.Pix[i:i+4], opaque.Pix[i:i+4])
					}
				}
			}
		}
		if empty == 0 || solid == 0 {
			t.Fatalf("hdr=%v: %d transparent and %d opaque pixels, want both", hdr, empty, solid)
		}
		if a := opaque.Pix[3]; a != 255 {
			t.Fatalf("hdr=%v: default background alpha = %d, want 255", hdr, a)
		}
	}
}

// TestRenderImageHonorsEnvironmentFXAA checks that a scene with antialiasing: fxaa renders as render3d.ApplyFXAA over the antialiasing: none render, that the option overrides the scene, and that msaa modes raise the sample count.
func TestRenderImageHonorsEnvironmentFXAA(t *testing.T) {
	none := renderOpts(t, floatingBoxDoc("none", false), scenemodel.RenderImageOptions{})
	fxaa := renderOpts(t, floatingBoxDoc("fxaa", false), scenemodel.RenderImageOptions{})
	want := render3d.ApplyFXAA(none, render3d.FXAAOptions{})
	if d, x, y := maxChannelDiff(fxaa, want); d != 0 {
		t.Fatalf("fxaa scene differs from ApplyFXAA(none) by %d at (%d, %d)", d, x, y)
	}
	if d, _, _ := maxChannelDiff(fxaa, none); d == 0 {
		t.Fatal("fxaa changed no pixel")
	}
	// The option overrides the scene in both directions.
	if d, _, _ := maxChannelDiff(renderOpts(t, floatingBoxDoc("fxaa", false), scenemodel.RenderImageOptions{Antialiasing: "none"}), none); d != 0 {
		t.Fatal(`Antialiasing: "none" did not turn the scene's fxaa off`)
	}
	if d, _, _ := maxChannelDiff(renderOpts(t, floatingBoxDoc("", false), scenemodel.RenderImageOptions{Antialiasing: "fxaa"}), want); d != 0 {
		t.Fatal(`Antialiasing: "fxaa" did not apply FXAA`)
	}
	// A default scene is unchanged by the new options.
	if d, _, _ := maxChannelDiff(renderOpts(t, floatingBoxDoc("", false), scenemodel.RenderImageOptions{}), none); d != 0 {
		t.Fatal("a scene without antialiasing renders differently from antialiasing: none")
	}
	// msaa4x in the scene renders as MSAA: 4.
	msaa := renderOpts(t, floatingBoxDoc("msaa4x", false), scenemodel.RenderImageOptions{})
	explicit := renderOpts(t, floatingBoxDoc("", false), scenemodel.RenderImageOptions{MSAA: 4})
	if d, _, _ := maxChannelDiff(msaa, explicit); d != 0 {
		t.Fatal("antialiasing: msaa4x does not render as MSAA 4")
	}
	if _, err := scenemodel.RenderImage(floatingBoxDoc("", false), nil, scenemodel.RenderImageOptions{Antialiasing: "smaa"}); err == nil {
		t.Fatal("unknown Antialiasing accepted")
	}
}

// TestImageRendererLinearReadbackAndStats checks that RenderLinear's linear frame, tone-mapped on the CPU, matches the RGBA8 frame within 1/255, and that LastStats reports the frame's culling.
func TestImageRendererLinearReadbackAndStats(t *testing.T) {
	const w, h = 64, 48
	doc := floatingBoxDoc("", true)
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	ir, err := scenemodel.NewImageRenderer(built, scenemodel.RenderImageOptions{Width: w, Height: h, HDR: true})
	if err != nil {
		t.Fatalf("NewImageRenderer: %v", err)
	}
	defer ir.Close()
	if s := ir.LastStats(); s.TotalItems != 0 {
		t.Fatalf("LastStats before a frame = %+v, want zero", s)
	}
	cam, _ := built.ActiveCamera(float32(w) / h)
	display, err := ir.Render(cam)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	stats := ir.LastStats()
	if stats.VisibleItems == 0 || stats.TotalItems < stats.VisibleItems {
		t.Fatalf("LastStats = %+v, want visible items", stats)
	}
	lin, err := ir.RenderLinear(cam)
	if err != nil {
		t.Fatalf("RenderLinear: %v", err)
	}
	if lin.Width != w || lin.Height != h || len(lin.Pix) != w*h*4 {
		t.Fatalf("RenderLinear = %dx%d with %d values", lin.Width, lin.Height, len(lin.Pix))
	}
	tm, ok := ir.ToneMap()
	if !ok {
		t.Fatal("ToneMap reports the direct path")
	}
	worst := 0
	for y := range h {
		for x := range w {
			r, g, b, _ := lin.At(x, y)
			c := render3d.ApplyToneMap(math3d.Vec3{X: r, Y: g, Z: b}, tm)
			o := display.PixOffset(x, y)
			for i, v := range [3]float32{c.X, c.Y, c.Z} {
				got := int(math.Round(float64(min(max(v, 0), 1)) * 255))
				worst = max(worst, abs(got-int(display.Pix[o+i])))
			}
		}
	}
	if worst > 1 {
		t.Fatalf("tone-mapped linear frame differs from the RGBA8 frame by %d/255, want at most 1", worst)
	}

	// The same camera culls the same: LastStats matches PrepareScene on a renderer of its own.
	direct, err := scenemodel.NewImageRenderer(built, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("NewImageRenderer: %v", err)
	}
	defer direct.Close()
	if _, err := direct.RenderLinear(cam); err == nil {
		t.Fatal("RenderLinear on the direct path returned no error")
	}
	if _, err := direct.Render(cam); err != nil {
		t.Fatalf("Render: %v", err)
	}
	if got := direct.LastStats(); got.CulledItems != stats.CulledItems || got.VisibleItems != stats.VisibleItems {
		t.Fatalf("direct LastStats culled/visible = %d/%d, HDR %d/%d", got.CulledItems, got.VisibleItems, stats.CulledItems, stats.VisibleItems)
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
