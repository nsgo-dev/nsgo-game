package scenemodel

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
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestSpotProjectorUploadedOnceAcrossRepeatedRenders(t *testing.T) {
	encode := func(c color.NRGBA) []byte {
		img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
		for y := range 16 {
			for x := range 16 {
				img.SetNRGBA(x, y, c)
			}
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatalf("png.Encode: %v", err)
		}
		return buf.Bytes()
	}
	fsys := fstest.MapFS{
		"textures/window.png":  {Data: encode(color.NRGBA{R: 255, G: 220, B: 180, A: 255})},
		"textures/checker.png": {Data: encode(color.NRGBA{R: 120, G: 200, B: 255, A: 255})},
	}
	src := `version: 4
name: Reuse
layers:
  - name: world
    objects:
      - id: floor
        scaleX: 8
        scaleZ: 8
        mesh: plane
      - id: spot_a
        x: -2
        "y": 4
        rotX: -1.5707964
        light:
          kind: spot
          intensity: 10
          range: 10
          outerCone: 35
          shadows: true
          projector: textures/window.png
      - id: spot_b
        x: 0
        "y": 4
        rotX: -1.5707964
        light:
          kind: spot
          intensity: 10
          range: 10
          outerCone: 35
          projector: textures/window.png
      - id: spot_c
        x: 2
        "y": 4
        rotX: -1.5707964
        light:
          kind: spot
          intensity: 10
          range: 10
          outerCone: 35
          projector: textures/checker.png
      - id: cam
        "y": 6
        posZ: 6
        rotX: -0.8
        camera:
          projection: perspective
          fov: 50
          current: true
`
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := Build(doc, scene3d.NewScene().Root(), NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	sr := gpu.NewSoftwareRenderer(64, 48, gpu.FormatDepth24Plus)
	defer sr.Close()
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{CookieTileSize: 32})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()

	// Two lights share textures/window.png and one uses textures/checker.png -> 2 GPU uploads total.
	if r.projectorUploadCount != 2 {
		t.Fatalf("projectorUploadCount = %d, want 2", r.projectorUploadCount)
	}
	texA := r.projectorTextures[built.Lights[0].Projector]
	texB := r.projectorTextures[built.Lights[1].Projector]
	texC := r.projectorTextures[built.Lights[2].Projector]
	if texA == nil || texA != texB || texC == nil || texA == texC {
		t.Fatalf("expected spot_a and spot_b to share one GPU projector texture, and spot_c to have a distinct one")
	}
	idA, idC := texA.Texture().ID(), texC.Texture().ID()

	cam, ok := built.ActiveCamera(64.0 / 48.0)
	if !ok {
		t.Fatal("no active camera")
	}

	for frame := range 6 {
		// Move spot_b slightly each frame to prove moving a spot light updates uniforms without re-uploading cookies.
		built.Lights[1].Node.Local.Pos.X = float32(frame) * 0.1
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("frame %d PrepareScene: %v", frame, err)
		}
		enc := sr.Device().BeginEncoder()
		r.RecordShadows(enc)
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.Draw(pass)
		pass.End()
		sr.Device().Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("frame %d software renderer: %v", frame, err)
		}
	}

	if r.projectorUploadCount != 2 {
		t.Errorf("projectorUploadCount after 6 renders = %d, want 2", r.projectorUploadCount)
	}
	if r.projectorTextures[built.Lights[0].Projector].Texture().ID() != idA || r.projectorTextures[built.Lights[2].Projector].Texture().ID() != idC {
		t.Errorf("projector GPU texture handles changed across frames")
	}
	if got := r.clustered.CookieAtlasUploads(); got != 2 {
		t.Errorf("clustered CookieAtlasUploads after 6 renders = %d, want 2 (packed once, reused across frames)", got)
	}
}

// A scene without projector lights keeps the clustered cookie atlas as the lazy 1x1 placeholder even when RendererOptions.CookieTileSize is set, and the lightmap light buffer sizes its atlas from the same option.
func TestCookieTileSizeOnlyAllocatesForProjectorScenes(t *testing.T) {
	doc, err := sceneformat.Parse([]byte("version: 4\nname: plain\nlayers:\n  - name: world\n    objects:\n      - id: floor\n        mesh: plane\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
	defer sr.Close()
	const tile = 32
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{CookieTileSize: 512})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	if got := r.clustered.CookieAtlasByteSize(); got > 4 {
		t.Errorf("clustered CookieAtlasByteSize without projectors = %d, want the 1x1 placeholder (4)", got)
	}
	_ = r.Close()

	r, err = NewRenderer(nil, sr.Device(), built, RendererOptions{CookieTileSize: tile})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()
	if err := r.ensureLightmapPipelines(0); err != nil {
		t.Fatalf("ensureLightmapPipelines: %v", err)
	}
	img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	tex, err := render3d.UploadTexture(nil, sr.Device(), img, render3d.TextureUpload{SRGB: true, Projector: true})
	if err != nil {
		t.Fatalf("UploadTexture: %v", err)
	}
	defer tex.Close()
	rig := render3d.LightRig{Spot: []render3d.SpotLight{{
		Position:       math3d.Vec3{Y: 4},
		Direction:      math3d.Vec3{Y: -1},
		Color:          math3d.Vec3One(),
		Intensity:      4,
		Range:          10,
		OuterConeAngle: 0.6,
		Projector:      tex,
	}}}
	if err := r.lmLightBuf.Update(nil, rig); err != nil {
		t.Fatalf("lightmap light buffer Update: %v", err)
	}
	if got, want := r.lmLightBuf.CookieAtlasByteSize(), uint64(4*tile*2*tile*4); got != want {
		t.Errorf("lightmap CookieAtlasByteSize = %d, want %d (RendererOptions.CookieTileSize %d)", got, want, tile)
	}
}
