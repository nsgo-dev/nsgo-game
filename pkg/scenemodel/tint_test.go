package scenemodel_test

import (
	"image"
	"image/color"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// tintDoc is an unlit-looking scene of two default-material boxes left and right of the view's center, lit head-on so their colors read in the image.
func tintDoc(leftTint, rightTint string) *sceneformat.SceneDoc {
	return &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Tint",
		Environment: &sceneformat.EnvironmentDoc{
			Sky:              &sceneformat.SkyDoc{Kind: sceneformat.SkyColor, Color: "#000000"},
			AmbientColor:     "#ffffff",
			AmbientIntensity: sceneformat.Float32(1),
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "sun", Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Intensity: sceneformat.Float32(2)}},
				{ID: "left", X: -1, Mesh: sceneformat.MeshBox, Tint: leftTint},
				{ID: "right", X: 1, Mesh: sceneformat.MeshBox, Tint: rightTint},
				{ID: "cam", PosZ: 5, Camera: &sceneformat.Camera3DDoc{Projection: sceneformat.ProjectionPerspective, FOV: sceneformat.Float32(50), Current: true}},
			},
		}},
	}
}

// tintFrames builds doc and draws it with one Renderer, calling between before each frame after the first, and returns each frame's image.
func tintFrames(t *testing.T, doc *sceneformat.SceneDoc, frames int, between func(b *scenemodel.Built)) []*image.RGBA {
	t.Helper()
	const w, h = 96, 64
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cam, ok := built.ActiveCamera(float32(w) / h)
	if !ok {
		t.Fatal("ActiveCamera returned none")
	}
	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "tint-test"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	var out []*image.RGBA
	for i := range frames {
		if i > 0 && between != nil {
			between(built)
		}
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			Label:            "tint-test",
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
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
		out = append(out, img)
	}
	return out
}

// boxPixels returns the pixels at the centers of the left and right boxes of tintDoc.
func boxPixels(img *image.RGBA) (left, right color.RGBA) {
	return img.RGBAAt(34, 32), img.RGBAAt(62, 32)
}

func reddish(c color.RGBA) bool   { return c.R > 2*c.G && c.R > 2*c.B }
func bluish(c color.RGBA) bool    { return c.B > 2*c.R && c.B > 2*c.G }
func greyish(c color.RGBA) bool   { return c.R > 0 && c.R == c.G && c.G == c.B }
func describe(c color.RGBA) []any { return []any{c.R, c.G, c.B} }

func TestTintRecolorsBoxesSharingOneMaterial(t *testing.T) {
	doc := tintDoc("#e04040", "#4060e0")
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	ids := map[uint32]bool{}
	for _, d := range built.Drawables {
		for _, p := range d.Parts {
			ids[p.MaterialID] = true
		}
	}
	if len(ids) != 1 {
		t.Fatalf("two tinted boxes use %d materials, want 1 shared material", len(ids))
	}
	img := tintFrames(t, doc, 1, nil)[0]
	left, right := boxPixels(img)
	if !reddish(left) {
		t.Errorf("left box tinted #e04040 = %v, want red", describe(left))
	}
	if !bluish(right) {
		t.Errorf("right box tinted #4060e0 = %v, want blue", describe(right))
	}
}

func TestTintWriteShowsOnNextFrame(t *testing.T) {
	frames := tintFrames(t, tintDoc("", ""), 2, func(b *scenemodel.Built) {
		b.Objects["left"].UserData.(*sceneformat.ObjectDoc).Tint = "#ff0000"
	})
	left, right := boxPixels(frames[0])
	if !greyish(left) || !greyish(right) {
		t.Fatalf("untinted boxes = %v and %v, want grey", describe(left), describe(right))
	}
	left2, right2 := boxPixels(frames[1])
	if !reddish(left2) {
		t.Errorf("left box after writing Tint = %v, want red", describe(left2))
	}
	if right2 != right {
		t.Errorf("right box changed from %v to %v though its tint did not", describe(right), describe(right2))
	}
}
