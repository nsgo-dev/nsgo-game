package scenemodel_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

const bloomW, bloomH = 128, 96

const glowOrbSceneYAML = `version: 4
name: Glow
environment:
  sky: {kind: color, color: "#05060a"}
  tonemapping: aces
  glow: {intensity: 1.2, threshold: 0.8, softKnee: 0.5, radius: 2, halfRes: true}
layers:
  - name: world
    objects:
      - id: cam
        posZ: 5
        camera: {fov: 50, current: true}
      - id: key
        rotX: -40
        light: {kind: directional, intensity: 0.3}
      - id: orb
        mesh: sphere
        material: materials/neon.material.yaml
`

const neonMaterialYAML = `type: material
version: 1
name: Neon
baseColor: "#202020"
emissive: "#ffb040"
roughness: 0.4
`

const hdrNeonMaterialYAML = `type: material
version: 1
name: HDRNeon
baseColor: "#202020"
emissive: "#ffb040"
emissiveMap:
  texture: textures/white.png
  strength: 4
roughness: 0.4
`

func whitePNGBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for y := range 2 {
		for x := range 2 {
			img.SetRGBA(x, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func glowAssets(t *testing.T) *scenemodel.Assets {
	t.Helper()
	return scenemodel.NewAssets(fstest.MapFS{
		"materials/neon.material.yaml":     {Data: []byte(neonMaterialYAML)},
		"materials/hdr_neon.material.yaml": {Data: []byte(hdrNeonMaterialYAML)},
		"textures/white.png":               {Data: whitePNGBytes(t)},
	})
}

func parseGlowOrbDoc(t *testing.T, withGlow bool) *sceneformat.SceneDoc {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(glowOrbSceneYAML))
	if err != nil {
		t.Fatalf("sceneformat.Parse: %v", err)
	}
	if !withGlow {
		doc.Environment.Glow = nil
	}
	return doc
}

func renderWithRendererRecordScene(t *testing.T, built *scenemodel.Built, w, h, samples int) *image.RGBA {
	t.Helper()
	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	t.Cleanup(sr.Close)
	dev := sr.Device()

	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		Label:       "glow-test",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
		SampleCount: samples,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Errorf("Renderer.Close: %v", err)
		}
	})
	r.SetViewport(float32(w), float32(h))
	cam, ok := built.ActiveCamera(float32(w) / float32(h))
	if !ok {
		t.Fatal("ActiveCamera returned none")
	}
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	enc := dev.BeginEncoder()
	r.RecordScene(enc, gpu.RenderPassDesc{
		Label: "main",
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: r.ClearColor(core.RGB(0x000000)),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   1,
		},
	})
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	src := sr.Image()
	out := image.NewRGBA(src.Bounds())
	copy(out.Pix, src.Pix)
	return out
}

func renderGlowApp(t *testing.T, doc *sceneformat.SceneDoc, assets scenemodel.ModelResolver, testOpts ...nsgotest.Option) *image.RGBA {
	t.Helper()
	built := buildDoc(t, doc, assets)
	cam, ok := built.ActiveCamera(float32(bloomW) / float32(bloomH))
	if !ok {
		t.Fatal("ActiveCamera returned none")
	}
	var r *scenemodel.Renderer
	opts := append([]nsgotest.Option{nsgotest.Size(bloomW, bloomH), nsgotest.ManualFrames()}, testOpts...)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return gpu.View(cx, gpu.ViewProps{
			TestID: "viewport",
			Style:  core.Style{Width: core.Pt(bloomW), Height: core.Pt(bloomH)},
			OnReady: func(dev *gpu.Device) {
				var err error
				r, err = scenemodel.NewRenderer(cx, dev, built, scenemodel.RendererOptions{Label: "glow-view"})
				if err != nil {
					t.Fatalf("NewRenderer: %v", err)
				}
				r.SetViewport(bloomW, bloomH)
			},
			OnFrame: func(frame *gpu.Frame) {
				if _, err := r.PrepareScene(cam); err != nil {
					t.Fatalf("PrepareScene: %v", err)
				}
				r.RecordScene(frame, gpu.RenderPassDesc{
					Label: "display",
					ColorAttachments: []gpu.ColorAttachment{{
						LoadOp:     gpu.LoadClear,
						StoreOp:    gpu.StoreStore,
						ClearColor: r.ClearColor(core.RGB(0x000000)),
					}},
					DepthStencil: &gpu.DepthStencilAttachment{
						DepthLoadOp:  gpu.LoadClear,
						DepthStoreOp: gpu.StoreStore,
						ClearDepth:   1,
					},
				})
				frame.Submit()
			},
		})
	}, opts...)
	app.Advance(16 * time.Millisecond)
	img, err := app.GPUReadPixels("id:viewport")
	if err != nil {
		t.Fatalf("GPUReadPixels: %v", err)
	}
	return img
}

// silhouetteRightX finds the rightmost x on row y that differs significantly from the top-left background pixel.
func silhouetteRightX(img *image.RGBA, y int) int {
	bg := img.RGBAAt(0, 0)
	right := -1
	for x := range img.Bounds().Dx() {
		c := img.RGBAAt(x, y)
		if absDiff(c.R, bg.R) > 30 || absDiff(c.G, bg.G) > 30 || absDiff(c.B, bg.B) > 30 {
			right = x
		}
	}
	return right
}

func pixelLumaSum(c color.RGBA) int {
	return int(c.R) + int(c.G) + int(c.B)
}

func TestRendererGlowEmissiveSphereGoldenAndProfiles(t *testing.T) {
	assets := glowAssets(t)
	plainDoc := parseGlowOrbDoc(t, false)
	glowDoc := parseGlowOrbDoc(t, true)

	plain := renderWithRendererRecordScene(t, buildDoc(t, plainDoc, assets), bloomW, bloomH, 1)
	glow := renderWithRendererRecordScene(t, buildDoc(t, glowDoc, assets), bloomW, bloomH, 1)

	midY := bloomH / 2
	edgeX := silhouetteRightX(plain, midY)
	if edgeX < bloomW/2 || edgeX+6 >= bloomW {
		t.Fatalf("unexpected sphere silhouette right edge %d on row %d", edgeX, midY)
	}

	// Pixels a fixed distance outside the sphere silhouette must be brighter with glow than without it.
	for _, offset := range []int{2, 4, 6} {
		px := edgeX + offset
		pPlain := plain.RGBAAt(px, midY)
		pGlow := glow.RGBAAt(px, midY)
		if pixelLumaSum(pGlow) <= pixelLumaSum(pPlain)+6 {
			t.Errorf("halo pixel (%d, %d) offset +%d: glow=%v plain=%v, want visible orange halo outside silhouette", px, midY, offset, pGlow, pPlain)
		}
		if pGlow.R <= pGlow.B {
			t.Errorf("halo pixel (%d, %d) offset +%d: glow=%v, want warm orange tint (R > B)", px, midY, offset, pGlow)
		}
	}

	assertReference(t, gametest.GoldenPath("", "renderer_glow_orb_plain"), plain)
	assertReference(t, gametest.GoldenPath("", "renderer_glow_orb"), glow)

	// RenderImage matches Renderer.RecordScene for the glow scene.
	ri, err := scenemodel.RenderImage(glowDoc, assets, scenemodel.RenderImageOptions{Width: bloomW, Height: bloomH})
	if err != nil {
		t.Fatalf("RenderImage(glow): %v", err)
	}
	if d, x, y := maxChannelDiff(ri, glow); d > 1 {
		t.Errorf("RenderImage(glow) differs from Renderer.RecordScene by %d at (%d, %d): %v vs %v", d, x, y, ri.RGBAAt(x, y), glow.RGBAAt(x, y))
	}

	// Full and NoGPUCompute profiles through nsgotest.Start must both produce the halo deterministically.
	full1 := renderGlowApp(t, glowDoc, assets)
	full2 := renderGlowApp(t, glowDoc, assets)
	if !bytes.Equal(full1.Pix, full2.Pix) {
		t.Fatal("two full-profile runs of the glow scene differ")
	}
	noComp1 := renderGlowApp(t, glowDoc, assets, nsgotest.NoGPUCompute())
	noComp2 := renderGlowApp(t, glowDoc, assets, nsgotest.NoGPUCompute())
	if !bytes.Equal(noComp1.Pix, noComp2.Pix) {
		t.Fatal("two NoGPUCompute-profile runs of the glow scene differ")
	}
	if d, x, y := maxChannelDiff(full1, noComp1); d > 1 {
		t.Errorf("full and NoGPUCompute glow renders differ by %d at (%d, %d)", d, x, y)
	}
	if pFull, pPlain := full1.RGBAAt(edgeX+4, midY), plain.RGBAAt(edgeX+4, midY); pixelLumaSum(pFull) <= pixelLumaSum(pPlain)+6 {
		t.Errorf("full-profile view halo (%d, %d) = %v vs plain %v, want halo", edgeX+4, midY, pFull, pPlain)
	}
	if pNoComp, pPlain := noComp1.RGBAAt(edgeX+4, midY), plain.RGBAAt(edgeX+4, midY); pixelLumaSum(pNoComp) <= pixelLumaSum(pPlain)+6 {
		t.Errorf("NoGPUCompute view halo (%d, %d) = %v vs plain %v, want halo", edgeX+4, midY, pNoComp, pPlain)
	}
}

func TestRendererGlowHDRThresholdSkipsLDR(t *testing.T) {
	assets := glowAssets(t)
	makeDoc := func(withGlow bool) *sceneformat.SceneDoc {
		env := &sceneformat.EnvironmentDoc{
			Sky:         &sceneformat.SkyDoc{Kind: sceneformat.SkyColor, Color: "#05060a"},
			Tonemapping: sceneformat.TonemapACES,
		}
		if withGlow {
			env.Glow = &sceneformat.GlowDoc{
				Intensity: sceneformat.Float32(1.5),
				Threshold: sceneformat.Float32(1.5),
				SoftKnee:  sceneformat.Float32(0.1),
				Radius:    2,
				HalfRes:   true,
			}
		}
		return &sceneformat.SceneDoc{
			Version:     sceneformat.CurrentVersion,
			Name:        "HDRvsLDR",
			Environment: env,
			Layers: []sceneformat.LayerDoc{{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{ID: "cam", PosZ: 7, Camera: &sceneformat.Camera3DDoc{FOV: sceneformat.Float32(50), Current: true}},
					{ID: "key", RotX: -40, Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Intensity: sceneformat.Float32(0.2)}},
					{ID: "hdr_orb", X: -2.0, Mesh: sceneformat.MeshSphere, Material: "materials/hdr_neon.material.yaml"},
					{ID: "ldr_orb", X: 2.0, Mesh: sceneformat.MeshSphere, Material: "materials/neon.material.yaml"},
				},
			}},
		}
	}

	plain := renderWithRendererRecordScene(t, buildDoc(t, makeDoc(false), assets), bloomW, bloomH, 1)
	glow := renderWithRendererRecordScene(t, buildDoc(t, makeDoc(true), assets), bloomW, bloomH, 1)

	midY := bloomH / 2
	bg := plain.RGBAAt(0, 0)
	// Find the leftmost edge of the left (HDR) sphere and the rightmost edge of the right (LDR) sphere.
	hdrLeft := -1
	for x := 0; x < bloomW/2; x++ {
		c := plain.RGBAAt(x, midY)
		if absDiff(c.R, bg.R) > 30 || absDiff(c.G, bg.G) > 30 || absDiff(c.B, bg.B) > 30 {
			hdrLeft = x
			break
		}
	}
	ldrRight := -1
	for x := bloomW - 1; x >= bloomW/2; x-- {
		c := plain.RGBAAt(x, midY)
		if absDiff(c.R, bg.R) > 30 || absDiff(c.G, bg.G) > 30 || absDiff(c.B, bg.B) > 30 {
			ldrRight = x
			break
		}
	}
	if hdrLeft < 6 || ldrRight < bloomW/2 || ldrRight+6 >= bloomW {
		t.Fatalf("unexpected sphere edges hdrLeft=%d ldrRight=%d", hdrLeft, ldrRight)
	}

	hdrHalo := glow.RGBAAt(hdrLeft-4, midY)
	hdrPlain := plain.RGBAAt(hdrLeft-4, midY)
	if pixelLumaSum(hdrHalo) <= pixelLumaSum(hdrPlain)+15 {
		t.Errorf("HDR orb halo at (%d, %d): glow=%v plain=%v, want bright halo above threshold 1.5", hdrLeft-4, midY, hdrHalo, hdrPlain)
	}

	ldrHalo := glow.RGBAAt(ldrRight+4, midY)
	ldrPlain := plain.RGBAAt(ldrRight+4, midY)
	if d := max(absDiff(ldrHalo.R, ldrPlain.R), absDiff(ldrHalo.G, ldrPlain.G), absDiff(ldrHalo.B, ldrPlain.B)); d > 2 {
		t.Errorf("LDR orb outside silhouette at (%d, %d): glow=%v plain=%v (diff %d), want no bloom below threshold 1.5", ldrRight+4, midY, ldrHalo, ldrPlain, d)
	}

	assertReference(t, gametest.GoldenPath("", "renderer_glow_hdr_vs_ldr"), glow)
}

func readTextureRGBA(t *testing.T, sr *gpu.SoftwareRenderer, tex *gpu.Texture, w, h int) *image.RGBA {
	t.Helper()
	var (
		got []byte
		err error
	)
	sr.Device().ReadTexture(tex, gpu.TextureRegion{Width: uint32(w), Height: uint32(h)}, func(raw []byte, readErr error) {
		err = readErr
		got = append([]byte(nil), raw...)
	})
	sr.WaitIdle()
	if srErr := sr.LastError(); srErr != nil {
		t.Fatalf("software renderer: %v", srErr)
	}
	if err != nil {
		t.Fatalf("ReadTexture: %v", err)
	}
	return &image.RGBA{Pix: got, Stride: w * 4, Rect: image.Rect(0, 0, w, h)}
}

func TestRendererGlowWithMSAA(t *testing.T) {
	assets := glowAssets(t)
	plainDoc := parseGlowOrbDoc(t, false)
	plainDoc.Environment.Antialiasing = "msaa4x"
	glowDoc := parseGlowOrbDoc(t, true)
	glowDoc.Environment.Antialiasing = "msaa4x"

	plainBuilt := buildDoc(t, plainDoc, assets)
	glowBuilt := buildDoc(t, glowDoc, assets)
	if glowBuilt.Environment.Antialiasing.SampleCount() != 4 {
		t.Fatalf("Antialiasing.SampleCount() = %d, want 4", glowBuilt.Environment.Antialiasing.SampleCount())
	}

	// Render through an explicit 4x MSAA render target (with ResolveTarget) via Renderer.RecordScene.
	renderMSAA := func(built *scenemodel.Built) *image.RGBA {
		sr := gpu.NewSoftwareRendererFromConfig(bloomW, bloomH, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
		t.Cleanup(sr.Close)
		dev := sr.Device()
		msaa, err := render3d.NewMSAATarget(nil, dev, render3d.MSAATargetDesc{
			Label:       "glow-msaa",
			Width:       bloomW,
			Height:      bloomH,
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth24Plus,
			SampleCount: built.Environment.Antialiasing.SampleCount(),
		})
		if err != nil {
			t.Fatalf("NewMSAATarget: %v", err)
		}
		t.Cleanup(func() { _ = msaa.Close() })
		r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
			Label:       "glow-msaa-renderer",
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth24Plus,
			SampleCount: msaa.SampleCount(),
		})
		if err != nil {
			t.Fatalf("NewRenderer(MSAA): %v", err)
		}
		t.Cleanup(func() { _ = r.Close() })
		r.SetViewport(bloomW, bloomH)
		cam, ok := built.ActiveCamera(float32(bloomW) / float32(bloomH))
		if !ok {
			t.Fatal("ActiveCamera returned none")
		}
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		enc := dev.BeginEncoder()
		passDesc, err := msaa.RenderPassDesc(r.ClearColor(core.RGB(0x000000)), 1)
		if err != nil {
			t.Fatalf("msaa.RenderPassDesc: %v", err)
		}
		r.RecordScene(enc, passDesc)
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		return readTextureRGBA(t, sr, msaa.OutputTexture(), bloomW, bloomH)
	}

	plain := renderMSAA(plainBuilt)
	glow := renderMSAA(glowBuilt)

	midY := bloomH / 2
	edgeX := silhouetteRightX(plain, midY)
	if edgeX < bloomW/2 || edgeX+6 >= bloomW {
		t.Fatalf("unexpected MSAA sphere silhouette right edge %d", edgeX)
	}
	if pGlow, pPlain := glow.RGBAAt(edgeX+4, midY), plain.RGBAAt(edgeX+4, midY); pixelLumaSum(pGlow) <= pixelLumaSum(pPlain)+6 {
		t.Errorf("MSAA glow halo (%d, %d) = %v vs plain %v, want visible halo", edgeX+4, midY, pGlow, pPlain)
	}

	// RenderImage with MSAA: 4 also succeeds and produces a halo.
	ri, err := scenemodel.RenderImage(glowDoc, assets, scenemodel.RenderImageOptions{Width: bloomW, Height: bloomH, MSAA: 4})
	if err != nil {
		t.Fatalf("RenderImage(MSAA=4, glow): %v", err)
	}
	if pRI, pPlain := ri.RGBAAt(edgeX+4, midY), plain.RGBAAt(edgeX+4, midY); pixelLumaSum(pRI) <= pixelLumaSum(pPlain)+6 {
		t.Errorf("RenderImage MSAA glow halo (%d, %d) = %v vs plain %v, want visible halo", edgeX+4, midY, pRI, pPlain)
	}
}

func TestRendererGlowWithFogVolumes(t *testing.T) {
	assets := glowAssets(t)
	addFog := func(doc *sceneformat.SceneDoc) {
		doc.Layers[0].Objects = append(doc.Layers[0].Objects, sceneformat.ObjectDoc{
			ID:     "mist",
			PosZ:   1.5,
			ScaleX: sceneformat.Float32(6),
			ScaleY: sceneformat.Float32(4),
			ScaleZ: sceneformat.Float32(2),
			FogVolume: &sceneformat.FogVolumeDoc{
				Shape:    sceneformat.FogVolumeBox,
				Density:  sceneformat.Float32(0.35),
				Color:    "#305080",
				Emission: "#102038",
			},
		})
	}

	plainDoc := parseGlowOrbDoc(t, false)
	addFog(plainDoc)
	glowDoc := parseGlowOrbDoc(t, true)
	addFog(glowDoc)
	noFogGlowDoc := parseGlowOrbDoc(t, true)

	plain := renderWithRendererRecordScene(t, buildDoc(t, plainDoc, assets), bloomW, bloomH, 1)
	glow := renderWithRendererRecordScene(t, buildDoc(t, glowDoc, assets), bloomW, bloomH, 1)
	noFogGlow := renderWithRendererRecordScene(t, buildDoc(t, noFogGlowDoc, assets), bloomW, bloomH, 1)

	if bytes.Equal(glow.Pix, noFogGlow.Pix) {
		t.Fatal("fog volume had no visible effect on the glow render")
	}

	midY := bloomH / 2
	edgeX := silhouetteRightX(renderWithRendererRecordScene(t, buildDoc(t, parseGlowOrbDoc(t, false), assets), bloomW, bloomH, 1), midY)
	if edgeX < bloomW/2 || edgeX+6 >= bloomW {
		t.Fatalf("unexpected sphere silhouette right edge %d", edgeX)
	}
	if pGlow, pPlain := glow.RGBAAt(edgeX+4, midY), plain.RGBAAt(edgeX+4, midY); pixelLumaSum(pGlow) <= pixelLumaSum(pPlain)+6 {
		t.Errorf("fog+glow halo (%d, %d) = %v vs fog-plain %v, want visible halo", edgeX+4, midY, pGlow, pPlain)
	}
}

func TestRendererGlowResizeAndCloseNoLeak(t *testing.T) {
	assets := glowAssets(t)
	glowDoc := parseGlowOrbDoc(t, true)
	plainDoc := parseGlowOrbDoc(t, false)

	// Resize across multiple sizes and verify the halo renders cleanly at each size.
	sr := gpu.NewSoftwareRendererFromConfig(64, 48, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	t.Cleanup(sr.Close)
	dev := sr.Device()
	built := buildDoc(t, glowDoc, assets)
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		Label:       "glow-resize",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}

	if err := r.Resize(0, 64); err == nil {
		t.Error("Resize(0, 64) succeeded, want error")
	}
	if err := r.Resize(64, -1); err == nil {
		t.Error("Resize(64, -1) succeeded, want error")
	}

	for _, sz := range [][2]int{{64, 48}, {128, 96}, {80, 60}} {
		w, h := sz[0], sz[1]
		if err := r.Resize(w, h); err != nil {
			t.Fatalf("Resize(%d, %d): %v", w, h, err)
		}
		rt, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
			Label:       "resize-out",
			Width:       uint32(w),
			Height:      uint32(h),
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth24Plus,
		})
		if err != nil {
			t.Fatalf("CreateRenderTarget(%dx%d): %v", w, h, err)
		}
		cam, ok := built.ActiveCamera(float32(w) / float32(h))
		if !ok {
			t.Fatal("ActiveCamera returned none")
		}
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene(%dx%d): %v", w, h, err)
		}
		enc := dev.BeginEncoder()
		r.RecordScene(enc, gpu.RenderPassDesc{
			Label: "resize-pass",
			ColorAttachments: []gpu.ColorAttachment{{
				Texture:    rt.Color,
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: r.ClearColor(core.RGB(0x000000)),
			}},
			DepthStencil: &gpu.DepthStencilAttachment{
				Texture:      rt.Depth,
				DepthLoadOp:  gpu.LoadClear,
				DepthStoreOp: gpu.StoreStore,
				ClearDepth:   1,
			},
		})
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer(%dx%d): %v", w, h, err)
		}
		got := readTextureRGBA(t, sr, rt.Color, w, h)
		plain := renderWithRendererRecordScene(t, buildDoc(t, plainDoc, assets), w, h, 1)
		midY := h / 2
		edgeX := silhouetteRightX(plain, midY)
		if edgeX < w/2 || edgeX+3 >= w {
			t.Fatalf("unexpected silhouette edge %d at %dx%d", edgeX, w, h)
		}
		if pGlow, pPlain := got.RGBAAt(edgeX+3, midY), plain.RGBAAt(edgeX+3, midY); pixelLumaSum(pGlow) <= pixelLumaSum(pPlain)+4 {
			t.Errorf("resized %dx%d halo (%d, %d) = %v vs plain %v, want halo", w, h, edgeX+3, midY, pGlow, pPlain)
		}
		_ = rt.Close()
	}

	if err := r.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := r.Resize(64, 48); err == nil {
		t.Error("Resize after Close succeeded, want error")
	}

	// Repeated NewRenderer/Resize/RecordScene/Close cycles must leak zero tracked GPU resources.
	leakSR := gpu.NewSoftwareRendererFromConfig(64, 48, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	t.Cleanup(leakSR.Close)
	leakDev := leakSR.Device()
	if _, err := render3d.AttachPipelineCache(nil, leakDev); err != nil {
		t.Fatalf("AttachPipelineCache: %v", err)
	}
	baseTex, baseBuf := render3d.ResourceTotals()
	baseCount := len(render3d.Resources())

	for i := range 8 {
		rend, err := scenemodel.NewRenderer(nil, leakDev, built, scenemodel.RendererOptions{
			Label:       "glow-leak-cycle",
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth24Plus,
		})
		if err != nil {
			t.Fatalf("cycle %d NewRenderer: %v", i, err)
		}
		if err := rend.Resize(96, 64); err != nil {
			t.Fatalf("cycle %d Resize: %v", i, err)
		}
		if err := rend.Resize(64, 48); err != nil {
			t.Fatalf("cycle %d Resize back: %v", i, err)
		}
		cam, _ := built.ActiveCamera(64.0 / 48.0)
		if _, err := rend.PrepareScene(cam); err != nil {
			t.Fatalf("cycle %d PrepareScene: %v", i, err)
		}
		enc := leakDev.BeginEncoder()
		rend.RecordScene(enc, gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: rend.ClearColor(core.RGB(0x000000)),
			}},
			DepthStencil: &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1},
		})
		leakDev.Submit(enc.Finish())
		leakSR.WaitIdle()
		if err := leakSR.LastError(); err != nil {
			t.Fatalf("cycle %d software renderer: %v", i, err)
		}
		if err := rend.Close(); err != nil {
			t.Fatalf("cycle %d Close: %v", i, err)
		}
	}

	gotTex, gotBuf := render3d.ResourceTotals()
	gotCount := len(render3d.Resources())
	if gotTex != baseTex || gotBuf != baseBuf || gotCount != baseCount {
		t.Errorf("GPU resource leak after 8 NewRenderer/Resize/Close cycles: got (tex=%d, buf=%d, count=%d), want baseline (tex=%d, buf=%d, count=%d)",
			gotTex, gotBuf, gotCount, baseTex, baseBuf, baseCount)
	}
}

func TestRendererGlowSkipsAuxiliaryAOVAndUnlit(t *testing.T) {
	assets := glowAssets(t)
	plainDoc := parseGlowOrbDoc(t, false)
	glowDoc := parseGlowOrbDoc(t, true)

	for _, shading := range []scenemodel.Shading{
		scenemodel.ShadingUnlit,
		scenemodel.ShadingDepth,
		scenemodel.ShadingNormal,
		scenemodel.ShadingObjectID,
	} {
		t.Run(shading.String(), func(t *testing.T) {
			// RenderImage with non-lit shading must bypass bloom and match the non-glow scene pixel-for-pixel.
			want, err := scenemodel.RenderImage(plainDoc, assets, scenemodel.RenderImageOptions{
				Width:   bloomW,
				Height:  bloomH,
				Shading: shading,
			})
			if err != nil {
				t.Fatalf("RenderImage(plain, %s): %v", shading, err)
			}
			got, err := scenemodel.RenderImage(glowDoc, assets, scenemodel.RenderImageOptions{
				Width:   bloomW,
				Height:  bloomH,
				Shading: shading,
			})
			if err != nil {
				t.Fatalf("RenderImage(glow, %s): %v", shading, err)
			}
			if !bytes.Equal(got.Pix, want.Pix) {
				d, x, y := maxChannelDiff(got, want)
				t.Errorf("RenderImage(%s) with glow differs from plain by %d at (%d, %d): %v vs %v", shading, d, x, y, got.RGBAAt(x, y), want.RGBAAt(x, y))
			}

			// Renderer.RecordScene after SetShading must also draw directly into the caller's RGBA8 target without bloom.
			sr := gpu.NewSoftwareRendererFromConfig(bloomW, bloomH, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
			t.Cleanup(sr.Close)
			built := buildDoc(t, glowDoc, assets)
			r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{
				Label:       "glow-aov-" + shading.String(),
				ColorFormat: gpu.FormatRGBA8Unorm,
				DepthFormat: gpu.FormatDepth24Plus,
			})
			if err != nil {
				t.Fatalf("NewRenderer: %v", err)
			}
			t.Cleanup(func() { _ = r.Close() })
			r.SetViewport(bloomW, bloomH)
			if err := r.SetShading(shading); err != nil {
				t.Fatalf("SetShading(%s): %v", shading, err)
			}
			cam, ok := built.ActiveCamera(float32(bloomW) / float32(bloomH))
			if !ok {
				t.Fatal("ActiveCamera returned none")
			}
			if _, err := r.PrepareScene(cam); err != nil {
				t.Fatalf("PrepareScene: %v", err)
			}
			enc := sr.Device().BeginEncoder()
			r.RecordScene(enc, gpu.RenderPassDesc{
				Label: "aov-pass",
				ColorAttachments: []gpu.ColorAttachment{{
					LoadOp:     gpu.LoadClear,
					StoreOp:    gpu.StoreStore,
					ClearColor: r.ClearColor(core.RGB(0x000000)),
				}},
				DepthStencil: &gpu.DepthStencilAttachment{
					DepthLoadOp:  gpu.LoadClear,
					DepthStoreOp: gpu.StoreStore,
					ClearDepth:   1,
				},
			})
			sr.Device().Submit(enc.Finish())
			sr.WaitIdle()
			if err := sr.LastError(); err != nil {
				t.Fatalf("software renderer(%s): %v", shading, err)
			}
			gotDirect := sr.Image()
			if !bytes.Equal(gotDirect.Pix, want.Pix) {
				d, x, y := maxChannelDiff(gotDirect, want)
				t.Errorf("Renderer.RecordScene(%s) with glow differs from plain by %d at (%d, %d): %v vs %v", shading, d, x, y, gotDirect.RGBAAt(x, y), want.RGBAAt(x, y))
			}
		})
	}
}

func TestRendererGlowComposesWithScreenEffectsLensAndRegion(t *testing.T) {
	assets := glowAssets(t)
	glowDoc := parseGlowOrbDoc(t, true)
	glowDoc.Environment.ScreenEffects = []sceneformat.ScreenEffectDoc{{
		Effect: "vignette",
		Uniforms: map[string]any{
			"strength": 0.6,
			"radius":   0.45,
			"softness": 0.4,
			"color":    "#000000",
		},
	}}
	glowDoc.Environment.Lens = &sceneformat.LensDoc{
		ChromaticAberration: 0.01,
		Grain:               &sceneformat.FilmGrainDoc{Strength: 0.08, Seed: 7},
	}

	// RenderImage applies glow before tone mapping and vignette screenEffects after tone mapping.
	glowOnlyDoc := parseGlowOrbDoc(t, true)
	glowOnly, err := scenemodel.RenderImage(glowOnlyDoc, assets, scenemodel.RenderImageOptions{Width: bloomW, Height: bloomH})
	if err != nil {
		t.Fatalf("RenderImage(glowOnly): %v", err)
	}
	glowWithFX, err := scenemodel.RenderImage(glowDoc, assets, scenemodel.RenderImageOptions{Width: bloomW, Height: bloomH})
	if err != nil {
		t.Fatalf("RenderImage(glow+screenEffects): %v", err)
	}
	if bytes.Equal(glowOnly.Pix, glowWithFX.Pix) {
		t.Fatal("screenEffects had no visible effect after glow tone mapping")
	}

	// Built preserves Environment.Lens alongside Environment.Bloom, and LensChain composes cleanly on top.
	built := buildDoc(t, glowDoc, assets)
	if !built.Environment.HasBloom || !built.Environment.HasLens {
		t.Fatalf("HasBloom=%v HasLens=%v, want both true", built.Environment.HasBloom, built.Environment.HasLens)
	}
	chain, uniforms := built.Environment.LensChain(0)
	if chain == nil || len(uniforms) != 2 {
		t.Fatalf("LensChain(0) = (%v, len %d), want non-nil chain with 2 uniforms", chain, len(uniforms))
	}
	lensed, err := chain.Reference(glowWithFX, bloomW, bloomH, uniforms)
	if err != nil {
		t.Fatalf("LensChain.Reference: %v", err)
	}
	if bytes.Equal(lensed.Pix, glowWithFX.Pix) {
		t.Fatal("LensChain had no visible effect on glow+screenEffects frame")
	}

	// Region renders only the requested sub-rectangle cleanly with glow + screenEffects.
	region := image.Rect(bloomW/4, bloomH/4, 3*bloomW/4, 3*bloomH/4)
	regImg, err := scenemodel.RenderImage(glowDoc, assets, scenemodel.RenderImageOptions{
		Width:  bloomW,
		Height: bloomH,
		Region: region,
	})
	if err != nil {
		t.Fatalf("RenderImage(glow+region): %v", err)
	}
	if got, want := regImg.Bounds(), image.Rect(0, 0, region.Dx(), region.Dy()); got != want {
		t.Fatalf("region bounds = %v, want %v", got, want)
	}
	plainReg, err := scenemodel.RenderImage(parseGlowOrbDoc(t, false), assets, scenemodel.RenderImageOptions{
		Width:  bloomW,
		Height: bloomH,
		Region: region,
	})
	if err != nil {
		t.Fatalf("RenderImage(plain+region): %v", err)
	}
	if bytes.Equal(regImg.Pix, plainReg.Pix) {
		t.Fatal("region render with glow+screenEffects was identical to plain region render")
	}
}
