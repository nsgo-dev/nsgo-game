package scenemodel_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const tintCardSceneYAML = `version: 4
layers:
  - name: level
    objects:
      - id: card
        rotX: 1.5707963
        scaleX: 2.0
        scaleZ: 2.0
        mesh: plane
        material: materials/card.material.yaml
`

// tintMaskPNG encodes an 8x8 mask whose left four columns set region 0 (red) and whose right four set nothing.
func tintMaskPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for y := range 8 {
		for x := range 8 {
			c := color.NRGBA{A: 255}
			if x < 4 {
				c.R = 255
			}
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// tintCardRenderer builds the card scene with material and returns a function that draws a frame with it and the built scene.
func tintCardRenderer(t *testing.T, material string) (func() *image.RGBA, *scenemodel.Built) {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(tintCardSceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fstest.MapFS{
		"textures/mask.png":            {Data: tintMaskPNG(t)},
		"materials/card.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#d0d0d0'\nroughness: 0.8\ndoubleSided: true\n" + material)},
	}))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sr := gpu.NewSoftwareRenderer(renderWidth, renderHeight, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "tint"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return func() *image.RGBA {
		t.Helper()
		if _, err := r.Prepare(alphaBackdropCamera(), alphaBackdropLights()); err != nil {
			t.Fatalf("Prepare: %v", err)
		}
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x11151d)}},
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
		return img
	}, built
}

// TestTintMaskRecolorsOnlyMaskedTexels checks a material's tint mask (#4100): white colours draw the same pixels as no mask, a colour recolours the masked half of the card only, and changing Material.TintMask.Colors recolours it on the next frame without rebuilding the renderer.
func TestTintMaskRecolorsOnlyMaskedTexels(t *testing.T) {
	drawPlain, _ := tintCardRenderer(t, "")
	plain := drawPlain()
	drawWhite, _ := tintCardRenderer(t, "tintMask: {texture: textures/mask.png}\n")
	if n := countDiffPixels(plain, drawWhite()); n != 0 {
		t.Fatalf("white tint colours changed %d pixels, want none", n)
	}

	draw, built := tintCardRenderer(t, "tintMask: {texture: textures/mask.png, colors: ['#ff0000']}\n")
	var mat *scenemodel.Material
	for _, d := range built.Drawables {
		if d.Object == "card" {
			mat = &d.Parts[0].Material
		}
	}
	if mat == nil || mat.TintMaskTexture == nil || mat.TintMask.Colors != [render3d.MaxTintColors][3]float32{{1, 0, 0}, {1, 1, 1}, {1, 1, 1}, {1, 1, 1}} {
		t.Fatalf("card material = %+v, want a tint mask with a red first region", mat)
	}
	red := draw()
	cam := alphaBackdropCamera()
	ax, ay := projectPoint(cam, math3d.Vec3{X: -0.5})
	bx, by := projectPoint(cam, math3d.Vec3{X: 0.5})
	// The plane's UVs decide which side the mask's left columns land on: exactly one side changes.
	masked, unmasked := [2]int{ax, ay}, [2]int{bx, by}
	if red.RGBAAt(ax, ay) == plain.RGBAAt(ax, ay) {
		masked, unmasked = unmasked, masked
	}
	if got, want := red.RGBAAt(unmasked[0], unmasked[1]), plain.RGBAAt(unmasked[0], unmasked[1]); got != want {
		t.Errorf("unmasked pixel = %v, want the untinted %v", got, want)
	}
	if got, was := red.RGBAAt(masked[0], masked[1]), plain.RGBAAt(masked[0], masked[1]); int(got.R)+2 < int(was.R) || 2*int(got.G) > int(was.G) || 2*int(got.B) > int(was.B) {
		t.Errorf("masked pixel = %v, want the grey %v tinted red", got, was)
	}

	mat.TintMask.Colors[0] = [3]float32{0, 0, 1}
	blue := draw()
	if got, was := blue.RGBAAt(masked[0], masked[1]), plain.RGBAAt(masked[0], masked[1]); int(got.B)+2 < int(was.B) || 2*int(got.R) > int(was.R) || 2*int(got.G) > int(was.G) {
		t.Errorf("masked pixel after recolouring = %v, want the grey %v tinted blue", got, was)
	}
	if got, want := blue.RGBAAt(unmasked[0], unmasked[1]), plain.RGBAAt(unmasked[0], unmasked[1]); got != want {
		t.Errorf("unmasked pixel after recolouring = %v, want the untinted %v", got, want)
	}
}

func countDiffPixels(a, b *image.RGBA) int {
	n := 0
	for i := 0; i+3 < len(a.Pix) && i+3 < len(b.Pix); i += 4 {
		if a.Pix[i] != b.Pix[i] || a.Pix[i+1] != b.Pix[i+1] || a.Pix[i+2] != b.Pix[i+2] || a.Pix[i+3] != b.Pix[i+3] {
			n++
		}
	}
	return n
}
