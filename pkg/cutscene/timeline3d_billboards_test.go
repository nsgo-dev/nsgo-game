package cutscene_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// TestTimeline3DAnimatesLabelAndSprite3D checks that a timeline drives a sprite3d and a label3d as it drives other 3D objects: an animation track moves the sprite and tints it, and an activation track shows the label only inside its clip.
func TestTimeline3DAnimatesLabelAndSprite3D(t *testing.T) {
	const sceneYAML = `version: 4
name: BillboardCutscene
layers:
  - name: main
    objects:
      - id: cam
        posZ: 4
        camera: {fov: 45, current: true}
      - id: sprite
        sprite3d: {texture: sprites/white.png, pixelSize: 0.1}
      - id: label
        "y": -0.9
        label3d: {text: "OK", size: 0.5, billboard: true}
`
	const csYAML = `version: 2
kind: timeline
length: 3s
tracks:
  - id: move
    kind: animation
    target: sprite
    clips:
      - {start: 0s, duration: 2s, animation: move.animation.yaml, hold: true}
  - id: show
    kind: activation
    target: label
    clips:
      - {start: 1s, duration: 1s}
`
	white := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for i := range white.Pix {
		white.Pix[i] = 0xff
	}
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, white); err != nil {
		t.Fatal(err)
	}
	anim := newLinearAnim(2, linearTrack("", "x", 2, 0, 1.2), resource.Track{
		Property: animclip.PropertyTint,
		Colors:   []resource.ColorKey{{Time: 0, Color: "#ff3030"}, {Time: 2, Color: "#3050ff"}},
	})
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse scene: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{"sprites/white.png": {Data: pngData.Bytes()}}))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	tl, err := cutscene.NewTimelinePlayer(parseCutscene(t, csYAML), cutscene.TimelineTarget{
		Scene3D:       &cutscene.Scene3DTarget{Built: built},
		LoadAnimation: func(string) (*resource.Animation, error) { return anim, nil },
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}

	const w, h = 64, 64
	cam, ok := built.ActiveCamera(float32(w) / h)
	if !ok {
		t.Fatal("ActiveCamera returned none")
	}
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "cutscene-billboards"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	r.SetViewport(w, h)
	bg := color.RGBA{R: 0x10, G: 0x14, B: 0x1c, A: 0xff}
	render := func() *image.RGBA {
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x10141c)}},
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
	}
	// labelDrawn reports whether any pixel of the label's band below the sprite differs from the background.
	labelDrawn := func(img *image.RGBA) bool {
		for y := h * 3 / 4; y < h; y++ {
			for x := range w {
				if img.RGBAAt(x, y) != bg {
					return true
				}
			}
		}
		return false
	}

	tl.Seek(0)
	img := render()
	if c := img.RGBAAt(w/2, h/2); c.R < c.G+80 || c.R < c.B+80 {
		t.Fatalf("at 0s: sprite center = %v, want red", c)
	}
	if labelDrawn(img) {
		t.Error("at 0s: label drawn before its activation clip")
	}

	tl.Seek(1500 * time.Millisecond)
	img = render()
	if c := img.RGBAAt(w/2, h/2); c != bg {
		t.Errorf("at 1.5s: center = %v, want the background once the sprite moved right", c)
	}
	if !labelDrawn(img) {
		t.Error("at 1.5s: label not drawn inside its activation clip")
	}
	found := false
	for x := w / 2; x < w && !found; x++ {
		c := img.RGBAAt(x, h/2)
		found = c != bg && c.B > c.R
	}
	if !found {
		t.Error("at 1.5s: no blue-tinted sprite pixel right of center")
	}
}
