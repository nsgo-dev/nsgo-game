package scenemodel

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestSSRCloseAndResizeReleaseAllGPUResources(t *testing.T) {
	baseTex, baseBuf := render3d.ResourceTotals()

	img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for y := range 8 {
		for x := range 8 {
			img.SetNRGBA(x, y, color.NRGBA{R: 16, G: 16, B: 16, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	files := fstest.MapFS{
		"textures/rough.png": {Data: pngBuf.Bytes()},
		"materials/glossy.material.yaml": {Data: []byte(
			"type: material\nversion: 1\nname: Glossy\nbaseColor: '#30343a'\nroughness: 1.0\nroughnessMap: textures/rough.png\n",
		)},
		"materials/red.material.yaml": {Data: []byte(
			"type: material\nversion: 1\nname: Red\nbaseColor: '#c03030'\nroughness: 0.8\n",
		)},
	}
	doc, err := sceneformat.Parse([]byte(`version: 4
name: SSRLeakCheck
environment:
  sky:
    kind: color
    color: '#202428'
  ssr:
    maxSteps: 32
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
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := Build(doc, scene3d.NewScene().Root(), NewAssets(files))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	sr := gpu.NewSoftwareRendererFromConfig(64, 48, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth32Float})
	defer sr.Close()
	dev := sr.Device()

	r, err := NewRenderer(nil, dev, built, RendererOptions{
		Label:       "ssr.leak",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}

	// SSR pass and normal+roughness target must be created lazily, not in NewRenderer.
	if r.ssr.pass != nil || r.ssr.normalTex != nil {
		t.Fatalf("SSR resources created eagerly in NewRenderer: pass=%v normalTex=%v", r.ssr.pass, r.ssr.normalTex)
	}

	runAt := func(w, h uint32) {
		rt, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
			Label: "scene", Width: w, Height: h,
			ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth32Float,
		})
		if err != nil {
			t.Fatalf("CreateRenderTarget %dx%d: %v", w, h, err)
		}
		defer rt.Close()
		dst, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
			Label: "dst", Width: w, Height: h,
			ColorFormat: gpu.FormatRGBA8Unorm,
		})
		if err != nil {
			t.Fatalf("CreateRenderTarget dst %dx%d: %v", w, h, err)
		}
		defer dst.Close()

		cam, _ := built.ActiveCamera(float32(w) / float32(h))
		r.SetViewport(float32(w), float32(h))
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene %dx%d: %v", w, h, err)
		}
		enc := dev.BeginEncoder()
		r.RecordScene(enc, gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{Texture: rt.Color, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: r.ClearColor(core.RGB(0))}},
			DepthStencil:     &gpu.DepthStencilAttachment{Texture: rt.Depth, DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1},
		})
		if err := r.RecordPost(enc, rt.Color, rt.Depth, dst.Color); err != nil {
			t.Fatalf("RecordPost %dx%d: %v", w, h, err)
		}
		dev.Submit(enc.Finish())
		sr.WaitIdle()
	}

	runAt(32, 24)
	if r.ssr.pass == nil || !r.ssr.pass.Valid() {
		t.Fatal("SSRPass not created after first RecordPost")
	}
	if r.ssr.normalTex == nil || !r.ssr.normalTex.Valid() {
		t.Fatal("normal+roughness target not created after first RecordPost")
	}
	firstNormalTex := r.ssr.normalTex
	if d := firstNormalTex.Desc(); d.Width != 32 || d.Height != 24 {
		t.Fatalf("first normalTex size = %dx%d, want 32x24", d.Width, d.Height)
	}

	// Resize viewport and verify the old normal+roughness target is released and replaced.
	runAt(64, 48)
	if firstNormalTex.Valid() {
		t.Error("old normal+roughness target still valid after viewport resize (leaked)")
	}
	if r.ssr.normalTex == nil || !r.ssr.normalTex.Valid() {
		t.Fatal("resized normal+roughness target not valid")
	}
	if d := r.ssr.normalTex.Desc(); d.Width != 64 || d.Height != 48 {
		t.Fatalf("resized normalTex size = %dx%d, want 64x48", d.Width, d.Height)
	}
	if r.ssr.pass.Width() != 64 || r.ssr.pass.Height() != 48 {
		t.Fatalf("resized SSRPass size = %dx%d, want 64x48", r.ssr.pass.Width(), r.ssr.pass.Height())
	}

	// Capture live references before Close.
	ssrPass := r.ssr.pass
	normalTex := r.ssr.normalTex
	normalPipes := r.ssr.normalPipes
	whiteGroup := r.ssr.whiteGroup
	var roughGroups []*gpu.BindGroup
	for _, sm := range r.materials {
		if sm != nil && sm.roughGroup != nil {
			roughGroups = append(roughGroups, sm.roughGroup)
		}
	}
	if len(roughGroups) == 0 {
		t.Fatal("expected at least one material roughness bind group to be cached")
	}

	if err := r.Close(); err != nil {
		t.Fatalf("Renderer.Close 1: %v", err)
	}
	if err := r.Close(); err != nil {
		t.Fatalf("Renderer.Close 2: %v", err)
	}

	if ssrPass.Valid() {
		t.Error("SSRPass still valid after Renderer.Close")
	}
	if normalTex.Valid() {
		t.Error("normal+roughness target still valid after Renderer.Close")
	}
	for i, p := range normalPipes {
		if p != nil && p.Valid() {
			t.Errorf("normalPipes[%d] still valid after Renderer.Close", i)
		}
	}
	if whiteGroup != nil && whiteGroup.Valid() {
		t.Error("whiteGroup still valid after Renderer.Close")
	}
	for i, bg := range roughGroups {
		if bg.Valid() {
			t.Errorf("material roughGroup[%d] still valid after Renderer.Close", i)
		}
	}

	afterTex, afterBuf := render3d.ResourceTotals()
	if afterTex != baseTex || afterBuf != baseBuf {
		t.Errorf("render3d.ResourceTotals leaked: tex %d->%d, buf %d->%d", baseTex, afterTex, baseBuf, afterBuf)
	}
}
