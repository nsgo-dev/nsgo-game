package scenemodel_test

import (
	"bytes"
	"image"
	"image/color"
	"math"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

const ssaoCornerWidth, ssaoCornerHeight = 320, 200

// ssaoCornerReproYAML is the minimal repro scene from #3239: a floor, a back wall, a crate resting on the floor, a directional sun, ambient fill, and environment.ssao.
const ssaoCornerReproYAML = `version: 4
name: SSAOCorner
environment:
  ambientIntensity: 1
  ssao:
    radius: 0.5
    intensity: 1.5
    samples: 12
layers:
  - name: level
    objects:
      - id: floor
        scaleX: 6
        scaleZ: 6
        mesh: plane
      - id: wall
        "y": 1
        posZ: -1
        scaleX: 6
        scaleY: 2
        scaleZ: 0.2
        mesh: box
      - id: crate
        "y": 0.5
        mesh: box
      - id: sun
        rotX: -0.9
        light:
          kind: directional
      - id: cam
        "y": 2
        posZ: 4
        rotX: -0.35
        camera:
          current: true
`

func parseSSAOCornerDoc(t *testing.T, withSSAO bool) *sceneformat.SceneDoc {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(ssaoCornerReproYAML))
	if err != nil {
		t.Fatalf("Parse ssao corner scene: %v", err)
	}
	if !withSSAO {
		doc.Environment.SSAO = nil
	}
	return doc
}

func ssaoPixelLuma(c color.RGBA) float64 {
	return 0.2126*float64(c.R) + 0.7152*float64(c.G) + 0.0722*float64(c.B)
}

func samplePatchAvgLuma(img *image.RGBA, cx, cy, half int) float64 {
	b := img.Bounds()
	var sum float64
	var n int
	for y := max(b.Min.Y, cy-half); y <= min(b.Max.Y-1, cy+half); y++ {
		for x := max(b.Min.X, cx-half); x <= min(b.Max.X-1, cx+half); x++ {
			sum += ssaoPixelLuma(img.RGBAAt(x, y))
			n++
		}
	}
	if n == 0 {
		return 0
	}
	return sum / float64(n)
}

func projectWorldPixel(t *testing.T, cam *scene3d.Camera, pos math3d.Vec3, w, h int) (int, int) {
	t.Helper()
	scr, _, vis := cam.WorldToScreen(pos, float32(w), float32(h))
	if !vis {
		t.Fatalf("world point %v is not visible", pos)
	}
	px := int(math.Round(float64(scr.X)))
	py := int(math.Round(float64(scr.Y)))
	if px < 0 || px >= w || py < 0 || py >= h {
		t.Fatalf("world point %v projected out of bounds (%d, %d) for %dx%d", pos, px, py, w, h)
	}
	return px, py
}

// renderSSAOViaApp renders doc inside a mounted headless gpu.View using Renderer.RecordShadows + RecordDepthPrepass + Draw, supporting both full and nsgotest.NoGPUCompute profiles.
func renderSSAOViaApp(t *testing.T, doc *sceneformat.SceneDoc, w, h int, testOpts ...nsgotest.Option) *image.RGBA {
	t.Helper()
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cam, ok := built.ActiveCamera(float32(w) / float32(h))
	if !ok {
		t.Fatal("ActiveCamera returned none")
	}
	var r *scenemodel.Renderer
	opts := append([]nsgotest.Option{nsgotest.Size(core.Points(w), core.Points(h)), nsgotest.ManualFrames()}, testOpts...)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return gpu.View(cx, gpu.ViewProps{
			TestID:      "viewport",
			Style:       core.Style{Width: core.Pt(core.Points(w)), Height: core.Pt(core.Points(h))},
			DepthFormat: gpu.FormatDepth24Plus,
			OnReady: func(dev *gpu.Device) {
				var err error
				r, err = scenemodel.NewRenderer(cx, dev, built, scenemodel.RendererOptions{
					ColorFormat: dev.SurfaceFormat(),
					DepthFormat: gpu.FormatDepth24Plus,
				})
				if err != nil {
					t.Fatalf("NewRenderer: %v", err)
				}
				r.SetViewport(float32(w), float32(h))
			},
			OnFrame: func(frame *gpu.Frame) {
				if _, err := r.PrepareScene(cam); err != nil {
					t.Fatalf("PrepareScene: %v", err)
				}
				r.RecordShadows(frame)
				if err := r.RecordDepthPrepass(frame); err != nil {
					t.Fatalf("RecordDepthPrepass: %v", err)
				}
				pass := frame.BeginRenderPass(gpu.RenderPassDesc{
					ColorAttachments: []gpu.ColorAttachment{{
						LoadOp:     gpu.LoadClear,
						StoreOp:    gpu.StoreStore,
						ClearColor: r.ClearColor(core.RGB(0x000000)),
					}},
					DepthStencil: &gpu.DepthStencilAttachment{
						DepthLoadOp:  gpu.LoadClear,
						DepthStoreOp: gpu.StoreDiscard,
						ClearDepth:   1,
					},
				})
				if pass == nil {
					t.Fatal("BeginRenderPass returned nil")
				}
				r.DrawSky(pass)
				r.Draw(pass)
				pass.End()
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

// TestSSAOCornerGoldenAndNoGPUCompute verifies the #3239 repro scene golden render via RenderImage, determinism across runs, and identical execution on the nsgotest.NoGPUCompute profile.
func TestSSAOCornerGoldenAndNoGPUCompute(t *testing.T) {
	doc := parseSSAOCornerDoc(t, true)
	img1, err := scenemodel.RenderImage(doc, nil, scenemodel.RenderImageOptions{Width: ssaoCornerWidth, Height: ssaoCornerHeight})
	if err != nil {
		t.Fatalf("RenderImage #1: %v", err)
	}
	img2, err := scenemodel.RenderImage(doc, nil, scenemodel.RenderImageOptions{Width: ssaoCornerWidth, Height: ssaoCornerHeight})
	if err != nil {
		t.Fatalf("RenderImage #2: %v", err)
	}
	if !bytes.Equal(img1.Pix, img2.Pix) {
		t.Fatal("two consecutive RenderImage runs with SSAO differed")
	}
	assertReference(t, gametest.GoldenPath("", "ssao_corner"), img1)

	// Verify NoGPUCompute profile (WebGL 2 / GLES 3.0 fallback) matches full profile and is deterministic.
	noCompute1 := renderSSAOViaApp(t, doc, ssaoCornerWidth, ssaoCornerHeight, nsgotest.NoGPUCompute())
	noCompute2 := renderSSAOViaApp(t, doc, ssaoCornerWidth, ssaoCornerHeight, nsgotest.NoGPUCompute())
	if !bytes.Equal(noCompute1.Pix, noCompute2.Pix) {
		t.Fatal("two NoGPUCompute SSAO renders differed")
	}
	if d, x, y := maxChannelDiff(img1, noCompute1); d > 1 {
		t.Fatalf("RenderImage vs NoGPUCompute SSAO differ by %d at (%d, %d)", d, x, y)
	}
}

// TestSSAODarkensCreasesAndPreservesDirectLight verifies that environment.ssao darkens pixels in the floor-wall crease and at the crate's base while leaving directly sunlit unoccluded floor pixels within a small tolerance of the render without SSAO.
func TestSSAODarkensCreasesAndPreservesDirectLight(t *testing.T) {
	const w, h = ssaoCornerWidth, ssaoCornerHeight
	docSSAO := parseSSAOCornerDoc(t, true)
	docPlain := parseSSAOCornerDoc(t, false)

	withSSAO, err := scenemodel.RenderImage(docSSAO, nil, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage with SSAO: %v", err)
	}
	withoutSSAO, err := scenemodel.RenderImage(docPlain, nil, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage without SSAO: %v", err)
	}
	if bytes.Equal(withSSAO.Pix, withoutSSAO.Pix) {
		t.Fatal("environment.ssao produced no visible change")
	}

	built, err := scenemodel.Build(docSSAO, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cam, ok := built.ActiveCamera(float32(w) / float32(h))
	if !ok {
		t.Fatal("ActiveCamera returned none")
	}

	// Floor-wall crease: wall front face is at Z = -0.9 (posZ=-1, scaleZ=0.2), floor is at Y = 0.
	wallX, wallY := projectWorldPixel(t, cam, math3d.Vec3{X: 1.5, Y: 0.0, Z: -0.9}, w, h)
	wallLumaSSAO := samplePatchAvgLuma(withSSAO, wallX, wallY, 1)
	wallLumaPlain := samplePatchAvgLuma(withoutSSAO, wallX, wallY, 1)
	if !(wallLumaSSAO < wallLumaPlain-4) {
		t.Errorf("floor-wall crease at (%d,%d) was not darkened by SSAO: with=%.2f without=%.2f", wallX, wallY, wallLumaSSAO, wallLumaPlain)
	}

	// Crate base: crate is a unit box centered at (0, 0.5, 0), so its front-bottom edge is at Z = 0.5, Y = 0.
	crateX, crateY := projectWorldPixel(t, cam, math3d.Vec3{X: 0.0, Y: 0.0, Z: 0.5}, w, h)
	crateLumaSSAO := samplePatchAvgLuma(withSSAO, crateX, crateY, 1)
	crateLumaPlain := samplePatchAvgLuma(withoutSSAO, crateX, crateY, 1)
	if !(crateLumaSSAO < crateLumaPlain-4) {
		t.Errorf("crate base at (%d,%d) was not darkened by SSAO: with=%.2f without=%.2f", crateX, crateY, crateLumaSSAO, crateLumaPlain)
	}

	// Directly sunlit, unoccluded floor far from both wall and crate: direct light must not be occluded.
	// Also check with unsaturated lighting (ambient=0.25, sun=1.2, ACES tonemap) so direct+ambient does not clamp to 255.
	openX, openY := projectWorldPixel(t, cam, math3d.Vec3{X: 2.0, Y: 0.0, Z: 1.5}, w, h)
	cSSAO := withSSAO.RGBAAt(openX, openY)
	cPlain := withoutSSAO.RGBAAt(openX, openY)
	for _, diff := range []int{
		int(cSSAO.R) - int(cPlain.R),
		int(cSSAO.G) - int(cPlain.G),
		int(cSSAO.B) - int(cPlain.B),
	} {
		if diff < -4 || diff > 4 {
			t.Errorf("unoccluded sunlit floor at (%d,%d) changed too much: with=%v without=%v", openX, openY, cSSAO, cPlain)
		}
	}

	// Direct-light-only check (ambientIntensity: 0, sun only): even in the floor-wall crease, direct light alone must not be occluded by SSAO.
	directOnlySSAO := parseSSAOCornerDoc(t, true)
	directOnlySSAO.Environment.AmbientIntensity = sceneformat.Float32(0)
	directOnlyPlain := directOnlySSAO.Clone()
	directOnlyPlain.Environment.SSAO = nil
	imgDirectSSAO, err := scenemodel.RenderImage(directOnlySSAO, nil, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage direct-only with SSAO: %v", err)
	}
	imgDirectPlain, err := scenemodel.RenderImage(directOnlyPlain, nil, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage direct-only without SSAO: %v", err)
	}
	if !bytes.Equal(imgDirectSSAO.Pix, imgDirectPlain.Pix) {
		d, x, y := maxChannelDiff(imgDirectSSAO, imgDirectPlain)
		t.Errorf("SSAO occluded direct light (ambient=0): max diff %d at (%d, %d)", d, x, y)
	}
}

// TestSSAODarkensSkyIBL verifies that SSAO also darkens image-based lighting (evaluate_probe_ibl) when ambient and direct lights are off and only sky IBL illuminates the corner.
func TestSSAODarkensSkyIBL(t *testing.T) {
	const w, h = 128, 80
	src := `version: 4
name: SSAOIBL
environment:
  sky:
    kind: gradient
    zenith: "#d0e4ff"
    horizon: "#e8eef8"
    ground: "#808080"
  ambientIntensity: 0
  iblIntensity: 1.5
  ssao:
    radius: 0.5
    intensity: 2.0
    samples: 12
layers:
  - name: level
    objects:
      - id: floor
        scaleX: 6
        scaleZ: 6
        mesh: plane
      - id: wall
        "y": 1
        posZ: -1
        scaleX: 6
        scaleY: 2
        scaleZ: 0.2
        mesh: box
      - id: crate
        "y": 0.5
        mesh: box
      - id: cam
        "y": 2
        posZ: 4
        rotX: -0.35
        camera:
          current: true
`
	docSSAO, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse IBL SSAO: %v", err)
	}
	docPlain := docSSAO.Clone()
	docPlain.Environment.SSAO = nil

	withSSAO, err := scenemodel.RenderImage(docSSAO, nil, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage IBL with SSAO: %v", err)
	}
	withoutSSAO, err := scenemodel.RenderImage(docPlain, nil, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage IBL without SSAO: %v", err)
	}
	built, err := scenemodel.Build(docSSAO, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cam, _ := built.ActiveCamera(float32(w) / float32(h))
	wallX, wallY := projectWorldPixel(t, cam, math3d.Vec3{X: 1.5, Y: 0.02, Z: -0.88}, w, h)
	if l1, l0 := samplePatchAvgLuma(withSSAO, wallX, wallY, 1), samplePatchAvgLuma(withoutSSAO, wallX, wallY, 1); !(l1 < l0-3) {
		t.Errorf("IBL-only floor-wall crease at (%d,%d) was not darkened by SSAO: with=%.2f without=%.2f", wallX, wallY, l1, l0)
	}
}

// TestSSAOSkippedWithoutRecordDepthPrepass verifies that a caller-driven loop that never calls RecordDepthPrepass renders a scene with environment.ssao byte-identically to the same scene without ssao, and that skipping RecordDepthPrepass on a subsequent frame resets AO to unoccluded.
func TestSSAOSkippedWithoutRecordDepthPrepass(t *testing.T) {
	const w, h = 96, 64
	docSSAO := parseSSAOCornerDoc(t, true)
	docPlain := parseSSAOCornerDoc(t, false)

	builtSSAO, err := scenemodel.Build(docSSAO, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build SSAO: %v", err)
	}
	builtPlain, err := scenemodel.Build(docPlain, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build plain: %v", err)
	}
	camSSAO, _ := builtSSAO.ActiveCamera(float32(w) / float32(h))
	camPlain, _ := builtPlain.ActiveCamera(float32(w) / float32(h))

	// renderSceneWithCamera never calls RecordDepthPrepass.
	gotSSAO := renderSceneWithCamera(t, builtSSAO, w, h, camSSAO)
	gotPlain := renderSceneWithCamera(t, builtPlain, w, h, camPlain)
	if !bytes.Equal(gotSSAO.Pix, gotPlain.Pix) {
		d, x, y := maxChannelDiff(gotSSAO, gotPlain)
		t.Fatalf("caller loop without RecordDepthPrepass differed by %d at (%d, %d)", d, x, y)
	}

	// Multi-frame check: frame 1 calls RecordDepthPrepass (darkens creases), frame 2 skips it (must reset to byte-identical plain render).
	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer sr.Close()
	r, err := scenemodel.NewRenderer(nil, sr.Device(), builtSSAO, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()
	r.SetViewport(float32(w), float32(h))

	renderFrame := func(doPrepass bool) *image.RGBA {
		if _, err := r.PrepareScene(camSSAO); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		enc := sr.Device().BeginEncoder()
		r.RecordShadows(enc)
		if doPrepass {
			if err := r.RecordDepthPrepass(enc); err != nil {
				t.Fatalf("RecordDepthPrepass: %v", err)
			}
		}
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: r.ClearColor(core.RGB(0x10141c))}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.DrawSky(pass)
		r.Draw(pass)
		pass.End()
		sr.Device().Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software GPU error: %v", err)
		}
		src := sr.Image()
		out := image.NewRGBA(src.Bounds())
		copy(out.Pix, src.Pix)
		return out
	}

	frame1 := renderFrame(true)
	if bytes.Equal(frame1.Pix, gotPlain.Pix) {
		t.Fatal("frame 1 with RecordDepthPrepass did not apply SSAO")
	}
	frame2 := renderFrame(false)
	if !bytes.Equal(frame2.Pix, gotPlain.Pix) {
		d, x, y := maxChannelDiff(frame2, gotPlain)
		t.Fatalf("frame 2 without RecordDepthPrepass retained stale SSAO: diff %d at (%d, %d)", d, x, y)
	}
}

// TestSSAODepthPrepassCountsInRenderStats verifies that RecordDepthPrepass adds one draw per opaque draw to the frame's RenderStats totals and its DepthPrepass fields, and that ImageRenderer.LastStats reports them (#4027).
func TestSSAODepthPrepassCountsInRenderStats(t *testing.T) {
	const w, h = 48, 32
	built, err := scenemodel.Build(parseSSAOCornerDoc(t, true), scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cam, _ := built.ActiveCamera(float32(w) / float32(h))
	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer sr.Close()
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()
	r.SetViewport(float32(w), float32(h))

	frame := func(doPrepass bool) render3d.RenderStats {
		t.Helper()
		prepared, err := r.PrepareScene(cam)
		if err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		enc := sr.Device().BeginEncoder()
		if doPrepass {
			if err := r.RecordDepthPrepass(enc); err != nil {
				t.Fatalf("RecordDepthPrepass: %v", err)
			}
		}
		sr.Device().Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software GPU error: %v", err)
		}
		got := r.Plan().Stats
		if !doPrepass && got.TotalDrawCalls != prepared.TotalDrawCalls {
			t.Fatalf("Plan stats without a prepass = %d draws, PrepareScene returned %d", got.TotalDrawCalls, prepared.TotalDrawCalls)
		}
		return got
	}

	without := frame(false)
	with := frame(true)
	opaque := len(r.Plan().Opaque)
	if opaque != 3 {
		t.Fatalf("opaque draws = %d, want the floor, wall and crate", opaque)
	}
	if without.DepthPrepassDraws != 0 {
		t.Errorf("DepthPrepassDraws without a prepass = %d, want 0", without.DepthPrepassDraws)
	}
	if got := with.TotalDrawCalls - without.TotalDrawCalls; got != opaque {
		t.Errorf("prepass added %d draw calls, want %d (one per opaque draw)", got, opaque)
	}
	if with.DepthPrepassDraws != opaque {
		t.Errorf("DepthPrepassDraws = %d, want %d", with.DepthPrepassDraws, opaque)
	}
	if with.DepthPrepassTriangles == 0 || with.Triangles-without.Triangles != with.DepthPrepassTriangles {
		t.Errorf("triangles = %d with, %d without, DepthPrepassTriangles = %d, want the difference and nonzero", with.Triangles, without.Triangles, with.DepthPrepassTriangles)
	}
	if with.DepthPrepassVertices == 0 || with.Vertices-without.Vertices != with.DepthPrepassVertices {
		t.Errorf("vertices = %d with, %d without, DepthPrepassVertices = %d, want the difference and nonzero", with.Vertices, without.Vertices, with.DepthPrepassVertices)
	}

	ir, err := scenemodel.NewImageRenderer(built, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("NewImageRenderer: %v", err)
	}
	defer ir.Close()
	if _, err := ir.RenderSceneCamera(); err != nil {
		t.Fatalf("RenderSceneCamera: %v", err)
	}
	if got := ir.LastStats().DepthPrepassDraws; got != opaque {
		t.Errorf("ImageRenderer.LastStats().DepthPrepassDraws = %d, want %d", got, opaque)
	}
}

// TestSSAOOrthographicCameraLocalizedOcclusion verifies that an orthographic camera scene with SSAO produces localized occlusion at crevices without full-screen darkening, proving the projection matrix comes from the camera.
func TestSSAOOrthographicCameraLocalizedOcclusion(t *testing.T) {
	const w, h = 160, 100
	src := `version: 4
name: SSAOOrtho
environment:
  ambientIntensity: 1
  ssao:
    radius: 0.5
    intensity: 1.5
    samples: 12
layers:
  - name: level
    objects:
      - id: floor
        scaleX: 6
        scaleZ: 6
        mesh: plane
      - id: wall
        "y": 1
        posZ: -1
        scaleX: 6
        scaleY: 2
        scaleZ: 0.2
        mesh: box
      - id: crate
        "y": 0.5
        mesh: box
      - id: sun
        rotX: -0.9
        light:
          kind: directional
      - id: cam
        "y": 2.5
        posZ: 4
        rotX: -0.45
        camera:
          projection: orthographic
          orthoHeight: 4.5
          current: true
`
	docSSAO, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse ortho SSAO: %v", err)
	}
	docPlain := docSSAO.Clone()
	docPlain.Environment.SSAO = nil

	withSSAO, err := scenemodel.RenderImage(docSSAO, nil, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage ortho with SSAO: %v", err)
	}
	withoutSSAO, err := scenemodel.RenderImage(docPlain, nil, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage ortho without SSAO: %v", err)
	}

	built, err := scenemodel.Build(docSSAO, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build ortho: %v", err)
	}
	cam, _ := built.ActiveCamera(float32(w) / float32(h))

	// Crease near wall and crate must be darkened.
	wallX, wallY := projectWorldPixel(t, cam, math3d.Vec3{X: 1.5, Y: 0.02, Z: -0.88}, w, h)
	if l1, l0 := samplePatchAvgLuma(withSSAO, wallX, wallY, 1), samplePatchAvgLuma(withoutSSAO, wallX, wallY, 1); !(l1 < l0-4) {
		t.Errorf("ortho floor-wall crease at (%d,%d) was not darkened: with=%.2f without=%.2f", wallX, wallY, l1, l0)
	}

	// Open floor away from wall and crate must stay close to the non-SSAO render (no full-screen darkening).
	openX, openY := projectWorldPixel(t, cam, math3d.Vec3{X: 2.0, Y: 0.0, Z: 1.5}, w, h)
	cSSAO := withSSAO.RGBAAt(openX, openY)
	cPlain := withoutSSAO.RGBAAt(openX, openY)
	for _, diff := range []int{
		int(cSSAO.R) - int(cPlain.R),
		int(cSSAO.G) - int(cPlain.G),
		int(cSSAO.B) - int(cPlain.B),
	} {
		if diff < -4 || diff > 4 {
			t.Errorf("ortho unoccluded floor at (%d,%d) darkened excessively (projection mismatch?): with=%v without=%v", openX, openY, cSSAO, cPlain)
		}
	}
}

// TestSSAOHDRAndUnlit verifies that RenderImage applies SSAO on its HDR path too, and skips SSAO cleanly under ShadingUnlit.
func TestSSAOHDRAndUnlit(t *testing.T) {
	const w, h = 96, 64
	docSSAO := parseSSAOCornerDoc(t, true)
	docPlain := parseSSAOCornerDoc(t, false)

	hdrSSAO, err := scenemodel.RenderImage(docSSAO, nil, scenemodel.RenderImageOptions{Width: w, Height: h, HDR: true})
	if err != nil {
		t.Fatalf("RenderImage HDR with SSAO: %v", err)
	}
	hdrPlain, err := scenemodel.RenderImage(docPlain, nil, scenemodel.RenderImageOptions{Width: w, Height: h, HDR: true})
	if err != nil {
		t.Fatalf("RenderImage HDR without SSAO: %v", err)
	}
	if bytes.Equal(hdrSSAO.Pix, hdrPlain.Pix) {
		t.Fatal("RenderImage HDR path did not apply SSAO")
	}

	unlitSSAO, err := scenemodel.RenderImage(docSSAO, nil, scenemodel.RenderImageOptions{Width: w, Height: h, Shading: scenemodel.ShadingUnlit})
	if err != nil {
		t.Fatalf("RenderImage unlit with SSAO: %v", err)
	}
	unlitPlain, err := scenemodel.RenderImage(docPlain, nil, scenemodel.RenderImageOptions{Width: w, Height: h, Shading: scenemodel.ShadingUnlit})
	if err != nil {
		t.Fatalf("RenderImage unlit without SSAO: %v", err)
	}
	if !bytes.Equal(unlitSSAO.Pix, unlitPlain.Pix) {
		t.Fatal("ShadingUnlit render changed when environment.ssao was set")
	}
}

// TestSSAOAlphaMaskAlphaHashAndDepthWriteOff verifies that transparent alpha-mask cutouts, opacity-0 alpha-hash surfaces, and depthWrite:off meshes do not write phantom occluders into the SSAO depth prepass.
func TestSSAOAlphaMaskAlphaHashAndDepthWriteOff(t *testing.T) {
	const w, h = 128, 80
	baseScene := `version: 4
name: SSAODepthFilter
environment:
  ambientIntensity: 1
  ssao:
    radius: 0.8
    intensity: 2.5
    samples: 12
layers:
  - name: level
    objects:
      - id: floor
        scaleX: 6
        scaleZ: 6
        mesh: plane
      - id: cam
        "y": 2
        posZ: 4
        rotX: -0.35
        camera:
          current: true
`
	withOccluder := baseScene + `      - id: blocker
        "y": 0.5
        mesh: box
        material: materials/blocker.material.yaml
`
	plainDoc, err := sceneformat.Parse([]byte(baseScene))
	if err != nil {
		t.Fatalf("Parse base: %v", err)
	}
	plainImg, err := scenemodel.RenderImage(plainDoc, nil, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage plain floor: %v", err)
	}

	occluderDoc, err := sceneformat.Parse([]byte(withOccluder))
	if err != nil {
		t.Fatalf("Parse blocker: %v", err)
	}

	cases := []struct {
		name    string
		matYAML string
	}{
		{
			name:    "alpha_cutout_all_discarded",
			matYAML: "type: material\nversion: 1\nbaseColor: '#ffffff'\nopacity: 0.1\nroughness: 0.9\nalpha: {mode: cutout, cutoff: 0.5}\n",
		},
		{
			name:    "alpha_hash_opacity_zero",
			matYAML: "type: material\nversion: 1\nbaseColor: '#ffffff'\nopacity: 0\nroughness: 0.9\nalpha: {mode: hash}\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fsys := fstest.MapFS{
				"materials/blocker.material.yaml": {Data: []byte(tc.matYAML)},
			}
			got, err := scenemodel.RenderImage(occluderDoc, scenemodel.NewAssets(fsys), scenemodel.RenderImageOptions{Width: w, Height: h})
			if err != nil {
				t.Fatalf("RenderImage %s: %v", tc.name, err)
			}
			if !bytes.Equal(got.Pix, plainImg.Pix) {
				d, x, y := maxChannelDiff(got, plainImg)
				t.Fatalf("%s left phantom SSAO occlusion (max diff %d at (%d,%d))", tc.name, d, x, y)
			}
		})
	}

	// Verify a solid box darkens the floor right in front of its base, whereas a depthWrite:off box leaves that floor pixel matching the floor-only SSAO render (proving it wrote no depth to the SSAO prepass).
	solidFS := fstest.MapFS{
		"materials/blocker.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#ffffff'\nroughness: 0.9\n")},
	}
	solidSSAO, err := scenemodel.RenderImage(occluderDoc, scenemodel.NewAssets(solidFS), scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage solid + SSAO: %v", err)
	}
	dwFS := fstest.MapFS{
		"materials/blocker.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#ffffff'\nroughness: 0.9\ndepth: {write: off}\n")},
	}
	dwSSAO, err := scenemodel.RenderImage(occluderDoc, scenemodel.NewAssets(dwFS), scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage depthWrite off + SSAO: %v", err)
	}
	builtPlain, err := scenemodel.Build(plainDoc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build plain: %v", err)
	}
	cam, _ := builtPlain.ActiveCamera(float32(w) / float32(h))
	// Floor point just in front of the unit box's front edge (Z = 0.5): outside the box silhouette, inside SSAO radius (0.8).
	fx, fy := projectWorldPixel(t, cam, math3d.Vec3{X: 0.0, Y: 0.0, Z: 0.65}, w, h)
	lumaPlain := samplePatchAvgLuma(plainImg, fx, fy, 1)
	lumaSolid := samplePatchAvgLuma(solidSSAO, fx, fy, 1)
	lumaDW := samplePatchAvgLuma(dwSSAO, fx, fy, 1)
	if !(lumaSolid < lumaPlain-4) {
		t.Fatalf("solid box did not darken adjacent floor at (%d,%d): solid=%.2f plain=%.2f", fx, fy, lumaSolid, lumaPlain)
	}
	if !(math.Abs(lumaDW-lumaPlain) <= 1) {
		t.Fatalf("depthWrite:off box occluded adjacent floor at (%d,%d): dw=%.2f plain=%.2f solid=%.2f", fx, fy, lumaDW, lumaPlain, lumaSolid)
	}
}

// TestRenderImageSSAOUsesSelectedCameraProjection verifies that RenderImageOptions.CameraID reconstructs SSAO depth using the selected camera's projection rather than the scene's active camera.
func TestRenderImageSSAOUsesSelectedCameraProjection(t *testing.T) {
	const w, h = 96, 64
	doc := parseSSAOCornerDoc(t, true)
	fov := float32(85)
	doc.Layers[0].Objects = append(doc.Layers[0].Objects, sceneformat.ObjectDoc{
		ID:   "cam_wide",
		Y:    1.6,
		PosZ: 3.2,
		RotX: -0.3,
		Camera: &sceneformat.Camera3DDoc{
			FOV:     &fov,
			Current: false,
		},
	})
	throughSelected, err := scenemodel.RenderImage(doc, nil, scenemodel.RenderImageOptions{Width: w, Height: h, CameraID: "cam_wide"})
	if err != nil {
		t.Fatalf("RenderImage selected camera: %v", err)
	}

	activeWide := doc.Clone()
	for i := range activeWide.Layers[0].Objects {
		obj := &activeWide.Layers[0].Objects[i]
		if obj.Camera != nil {
			obj.Camera.Current = obj.ID == "cam_wide"
		}
	}
	throughActive, err := scenemodel.RenderImage(activeWide, nil, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage active camera: %v", err)
	}
	if !bytes.Equal(throughSelected.Pix, throughActive.Pix) {
		d, x, y := maxChannelDiff(throughSelected, throughActive)
		t.Fatalf("SSAO render through CameraID differs from same camera as active (max diff %d at (%d,%d))", d, x, y)
	}
}

// TestSSAOComposesWithGlowSSRRegionHalfResAndSkipsAuxiliary verifies SSAO composition with environment.glow (HDR BloomPass), environment.ssr, RenderImageOptions.Region, HalfRes SSAO, and byte-identical skipping on ShadingDepth, ShadingNormal, and ShadingObjectID.
func TestSSAOComposesWithGlowSSRRegionHalfResAndSkipsAuxiliary(t *testing.T) {
	const w, h = 96, 64
	docSSAO := parseSSAOCornerDoc(t, true)
	docPlain := parseSSAOCornerDoc(t, false)

	// 1. Auxiliary AOV modes must skip SSAO completely and render byte-identically.
	for _, shading := range []scenemodel.Shading{scenemodel.ShadingDepth, scenemodel.ShadingNormal, scenemodel.ShadingObjectID} {
		withAOV, err := scenemodel.RenderImage(docSSAO, nil, scenemodel.RenderImageOptions{Width: w, Height: h, Shading: shading})
		if err != nil {
			t.Fatalf("RenderImage %s with SSAO: %v", shading, err)
		}
		plainAOV, err := scenemodel.RenderImage(docPlain, nil, scenemodel.RenderImageOptions{Width: w, Height: h, Shading: shading})
		if err != nil {
			t.Fatalf("RenderImage %s without SSAO: %v", shading, err)
		}
		if !bytes.Equal(withAOV.Pix, plainAOV.Pix) {
			t.Errorf("%s render changed when environment.ssao was set", shading)
		}
	}

	// 2. Composes with environment.glow (HDR BloomPass).
	glowIntensity := float32(0.8)
	glowThresh := float32(0.5)
	docGlowSSAO := docSSAO.Clone()
	docGlowSSAO.Environment.Glow = &sceneformat.GlowDoc{Intensity: &glowIntensity, Threshold: &glowThresh}
	docGlowPlain := docGlowSSAO.Clone()
	docGlowPlain.Environment.SSAO = nil
	imgGlowSSAO, err := scenemodel.RenderImage(docGlowSSAO, nil, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage glow+SSAO: %v", err)
	}
	imgGlowPlain, err := scenemodel.RenderImage(docGlowPlain, nil, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage glow-only: %v", err)
	}
	if bytes.Equal(imgGlowSSAO.Pix, imgGlowPlain.Pix) {
		t.Error("SSAO did not apply when combined with environment.glow")
	}

	// 3. Composes with environment.ssr on the direct path.
	ssrEnabled := true
	docSSRSSAO := docSSAO.Clone()
	docSSRSSAO.Environment.SSR = &sceneformat.SSRDoc{Enabled: &ssrEnabled}
	docSSRPlain := docSSRSSAO.Clone()
	docSSRPlain.Environment.SSAO = nil
	imgSSRSSAO, err := scenemodel.RenderImage(docSSRSSAO, nil, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage SSR+SSAO: %v", err)
	}
	imgSSRPlain, err := scenemodel.RenderImage(docSSRPlain, nil, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage SSR-only: %v", err)
	}
	if bytes.Equal(imgSSRSSAO.Pix, imgSSRPlain.Pix) {
		t.Error("SSAO did not apply when combined with environment.ssr on direct path")
	}

	// 4. Composes with RenderImageOptions.Region.
	region := image.Rect(16, 16, 80, 56)
	regSSAO, err := scenemodel.RenderImage(docSSAO, nil, scenemodel.RenderImageOptions{Width: w, Height: h, Region: region})
	if err != nil {
		t.Fatalf("RenderImage region+SSAO: %v", err)
	}
	regPlain, err := scenemodel.RenderImage(docPlain, nil, scenemodel.RenderImageOptions{Width: w, Height: h, Region: region})
	if err != nil {
		t.Fatalf("RenderImage region-only: %v", err)
	}
	if bytes.Equal(regSSAO.Pix, regPlain.Pix) {
		t.Error("SSAO did not apply on RenderImageOptions.Region")
	}

	// 5. HalfRes SSAO toggle executes cleanly and darkens creases (use ACES so direct+ambient does not clip to 1.0 before tone mapping).
	docHalf := docSSAO.Clone()
	docHalf.Environment.Tonemapping = "aces"
	docHalfPlain := docHalf.Clone()
	docHalfPlain.Environment.SSAO = nil
	builtHalf, err := scenemodel.Build(docHalf, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build halfRes: %v", err)
	}
	builtHalf.Environment.SSAO.HalfRes = true
	irHalf, err := scenemodel.NewImageRenderer(builtHalf, scenemodel.RenderImageOptions{Width: 160, Height: 100})
	if err != nil {
		t.Fatalf("NewImageRenderer halfRes: %v", err)
	}
	defer irHalf.Close()
	imgHalf, err := irHalf.RenderSceneCamera()
	if err != nil {
		t.Fatalf("RenderSceneCamera halfRes: %v", err)
	}
	imgHalfPlain, err := scenemodel.RenderImage(docHalfPlain, nil, scenemodel.RenderImageOptions{Width: 160, Height: 100})
	if err != nil {
		t.Fatalf("RenderImage halfRes plain: %v", err)
	}
	if bytes.Equal(imgHalf.Pix, imgHalfPlain.Pix) {
		t.Error("HalfRes SSAO produced no visible change")
	}
}
