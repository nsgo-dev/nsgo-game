package render3d_test

import (
	"errors"
	"image"
	"image/color"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// makeTestSDFFont builds a deterministic analytical single-page SDF font with crisp geometric
// glyphs 'I' (vertical bar), 'O' (hollow ring), 'H' (two bars + crossbar), and 'K' (bar + diagonals)
// in a 128x32 atlas (16 px em, distanceRange 4) for GPU golden and unit tests.
func makeTestSDFFont(t testing.TB) *text.SDFFont {
	t.Helper()
	const (
		atlasW    = 128
		atlasH    = 32
		distRange = 4.0
	)
	boxDist := func(x, y, x0, y0, x1, y1 float64) float64 {
		cx, cy := (x0+x1)*0.5, (y0+y1)*0.5
		hx, hy := (x1-x0)*0.5, (y1-y0)*0.5
		dx := math.Abs(x-cx) - hx
		dy := math.Abs(y-cy) - hy
		out := math.Hypot(math.Max(dx, 0), math.Max(dy, 0))
		in := math.Min(math.Max(dx, dy), 0)
		return -(out + in) // positive inside
	}
	segDist := func(px, py, ax, ay, bx, by, r float64) float64 {
		vx, vy := bx-ax, by-ay
		wx, wy := px-ax, py-ay
		c1 := wx*vx + wy*vy
		c2 := vx*vx + vy*vy
		u := 0.0
		if c2 > 0 {
			u = math.Min(math.Max(c1/c2, 0), 1)
		}
		dx, dy := px-(ax+u*vx), py-(ay+u*vy)
		return r - math.Hypot(dx, dy)
	}

	img := image.NewNRGBA(image.Rect(0, 0, atlasW, atlasH))
	for y := range atlasH {
		py := float64(y) + 0.5
		for x := range atlasW {
			px := float64(x) + 0.5
			sd := -distRange
			switch {
			case x >= 0 && x < 24 && y < 28: // 'I' at [0, 24)
				sd = boxDist(px, py, 9, 4, 15, 24)
			case x >= 28 && x < 56 && y < 28: // 'O' ring at [28, 56)
				d := math.Hypot(px-42, py-14)
				sd = 3.0 - math.Abs(d-7.0)
			case x >= 60 && x < 88 && y < 28: // 'H' at [60, 88)
				left := boxDist(px, py, 64, 4, 69, 24)
				right := boxDist(px, py, 79, 4, 84, 24)
				mid := boxDist(px, py, 64, 11.5, 84, 16.5)
				sd = math.Max(math.Max(left, right), mid)
			case x >= 92 && x < 120 && y < 28: // 'K' at [92, 120)
				stem := boxDist(px, py, 96, 4, 101, 24)
				top := segDist(px, py, 100, 14, 114, 6, 2.4)
				bot := segDist(px, py, 100, 14, 114, 22, 2.4)
				sd = math.Max(stem, math.Max(top, bot))
			}
			v := uint8(math.Round(math.Min(math.Max(sd/distRange+0.5, 0), 1) * 255))
			img.SetNRGBA(x, y, color.NRGBA{R: v, G: v, B: v, A: 255})
		}
	}

	const fntJSON = `{
		"atlas": {
			"type": "sdf",
			"distanceRange": 4,
			"size": 16,
			"width": 128,
			"height": 32,
			"yOrigin": "top"
		},
		"metrics": {
			"emSize": 1,
			"lineHeight": 1.25,
			"ascender": -1.0,
			"descender": 0.25
		},
		"glyphs": [
			{"unicode": 73, "advance": 0.85, "planeBounds": {"left": -0.25, "top": -1.0, "right": 1.25, "bottom": 0.75}, "atlasBounds": {"left": 0, "top": 0, "right": 24, "bottom": 28}},
			{"unicode": 79, "advance": 1.25, "planeBounds": {"left": -0.25, "top": -1.0, "right": 1.50, "bottom": 0.75}, "atlasBounds": {"left": 28, "top": 0, "right": 56, "bottom": 28}},
			{"unicode": 72, "advance": 1.25, "planeBounds": {"left": -0.25, "top": -1.0, "right": 1.50, "bottom": 0.75}, "atlasBounds": {"left": 60, "top": 0, "right": 88, "bottom": 28}},
			{"unicode": 75, "advance": 1.25, "planeBounds": {"left": -0.25, "top": -1.0, "right": 1.50, "bottom": 0.75}, "atlasBounds": {"left": 92, "top": 0, "right": 120, "bottom": 28}}
		]
	}`
	font, err := text.LoadSDFFontImage(img, []byte(fntJSON))
	if err != nil {
		t.Fatalf("LoadSDFFontImage: %v", err)
	}
	return font
}

func TestLabel3DWorldTextAndErrors(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	font := makeTestSDFFont(t)

	if _, err := render3d.NewGPUSDFTextAtlas(nil, nil, font, 0, render3d.GPUSDFTextAtlasOptions{}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("NewGPUSDFTextAtlas(nil dev) = %v, want ErrDeviceLost", err)
	}
	if _, err := render3d.NewGPUSDFTextAtlas(nil, dev, nil, 0, render3d.GPUSDFTextAtlasOptions{}); !errors.Is(err, render3d.ErrInvalidLabel3D) {
		t.Fatalf("NewGPUSDFTextAtlas(nil font) = %v, want ErrInvalidLabel3D", err)
	}
	if _, err := render3d.NewGPUSDFTextAtlas(nil, dev, font, 5, render3d.GPUSDFTextAtlasOptions{}); !errors.Is(err, render3d.ErrInvalidLabel3D) {
		t.Fatalf("NewGPUSDFTextAtlas(bad page) = %v, want ErrInvalidLabel3D", err)
	}
	if _, err := render3d.NewGPUSDFTextBatch(nil, nil, render3d.GPUSDFTextBatchOptions{}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("NewGPUSDFTextBatch(nil dev) = %v, want ErrDeviceLost", err)
	}

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })
	atlas, err := render3d.NewGPUSDFTextAtlas(nil, dev, font, 0, render3d.GPUSDFTextAtlasOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = atlas.Close() })
	if _, err := render3d.NewSDFTextPipeline(nil, dev, camBuf.Layout(), atlas.Layout(), nil, render3d.SDFTextPipelineOptions{Shaded: true}); !errors.Is(err, gpu.ErrInvalidDescriptor) {
		t.Fatalf("shaded SDF pipeline without lightLayout = %v, want ErrInvalidDescriptor", err)
	}
	if _, err := render3d.NewSDFTextPipeline(nil, dev, camBuf.Layout(), atlas.Layout(), nil, render3d.SDFTextPipelineOptions{AlphaMode: render3d.BillboardAlphaMode(9)}); !errors.Is(err, render3d.ErrInvalidLabel3D) {
		t.Fatalf("bad alpha mode = %v, want ErrInvalidLabel3D", err)
	}

	// Verify SDFTextLitWGSL compiles cleanly with a valid lightLayout.
	lightBuf, err := render3d.NewLightBuffer(nil, dev, render3d.LightRig{}, render3d.LightBufferOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lightBuf.Close() })
	litPipe, err := render3d.NewSDFTextPipeline(nil, dev, camBuf.Layout(), atlas.Layout(), lightBuf.Layout(), render3d.SDFTextPipelineOptions{
		ColorFormat: dev.SurfaceFormat(),
		DepthFormat: gpu.FormatDepth24Plus,
		AlphaMode:   render3d.BillboardBlend,
		Shaded:      true,
	})
	if err != nil {
		t.Fatalf("NewSDFTextPipeline(Shaded: true): %v", err)
	}
	t.Cleanup(func() { _ = litPipe.Close() })

	// Verify nil receiver, 0-quad upload, grow, and idempotent Close on GPUSDFTextBatch.
	var nilBatch *render3d.GPUSDFTextBatch
	if nilBatch.Valid() || nilBatch.Count() != 0 {
		t.Fatal("nil GPUSDFTextBatch reported non-zero state")
	}
	if err := nilBatch.Close(); err != nil {
		t.Fatalf("nil GPUSDFTextBatch.Close() = %v", err)
	}
	smallBatch, err := render3d.NewGPUSDFTextBatch(nil, dev, render3d.GPUSDFTextBatchOptions{Capacity: 2})
	if err != nil {
		t.Fatal(err)
	}
	if err := smallBatch.UploadQuads(nil, render3d.SDFTextUploadOptions{}); err != nil || smallBatch.Count() != 0 {
		t.Fatalf("empty UploadQuads = (%v, %d), want (nil, 0)", err, smallBatch.Count())
	}
	if err := smallBatch.UploadQuads(make([]text.WorldQuad, 6), render3d.SDFTextUploadOptions{}); err != nil || smallBatch.Count() != 6 {
		t.Fatalf("grow UploadQuads(6) = (%v, %d), want (nil, 6)", err, smallBatch.Count())
	}
	if err := smallBatch.Close(); err != nil {
		t.Fatalf("first smallBatch.Close() = %v", err)
	}
	if err := smallBatch.Close(); err != nil {
		t.Fatalf("second smallBatch.Close() = %v", err)
	}

	// Steady-state zero-alloc UploadQuads check.
	batch, err := render3d.NewGPUSDFTextBatch(nil, dev, render3d.GPUSDFTextBatchOptions{Capacity: 64})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = batch.Close() })
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 6}, math3d.DegToRad(60), 1, 0.1, 50)
	lbl := render3d.Label3D{
		Font:       font,
		Text:       "OHIO",
		Position:   math3d.Vec3{},
		ScreenSize: 24,
		AnchorX:    0.5,
		AnchorY:    0.5,
		Options:    text.SDFOptions{Color: core.RGB(0xffffff), Outline: 0.08, OutlineColor: core.RGB(0x101010)},
	}
	quads := lbl.AppendQuads(nil, cam)
	if len(quads) != 4 {
		t.Fatalf("len(quads) = %d, want 4", len(quads))
	}
	uploadOpts := render3d.SDFTextUploadOptions{ViewportHeight: 160}
	if err := batch.UploadQuads(quads, uploadOpts); err != nil {
		t.Fatal(err)
	}
	if allocs := testing.AllocsPerRun(50, func() {
		_, _ = batch.StageQuads(quads, uploadOpts)
	}); allocs != 0 {
		t.Fatalf("steady-state GPUSDFTextBatch.StageQuads allocs = %v, want 0", allocs)
	}
	if allocs := testing.AllocsPerRun(50, func() {
		if err := batch.UploadQuads(quads, uploadOpts); err != nil {
			t.Fatal(err)
		}
	}); !(allocs <= 1) {
		t.Fatalf("steady-state GPUSDFTextBatch.UploadQuads allocs = %v, want <= 1 (WriteBuffer copy)", allocs)
	}
}

// renderGPUView mounts a headless gpu.View of width x height with FormatDepth24Plus,
// runs onReady once when the device is ready, renders one frame via onDraw, and returns
// the readback RGBA image.
func renderGPUView(
	t *testing.T,
	width, height int,
	extraOpts []nsgotest.Option,
	onReady func(cx *core.Scope, dev *gpu.Device) error,
	onDraw func(pass *gpu.RenderPass) error,
) *image.RGBA {
	t.Helper()
	var (
		initErr error
		drew    bool
	)
	opts := append([]nsgotest.Option{nsgotest.Size(core.Points(width), core.Points(height)), nsgotest.ManualFrames()}, extraOpts...)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return gpu.View(cx, gpu.ViewProps{
			TestID:      "viewport",
			Style:       core.Style{Width: core.Pt(core.Points(width)), Height: core.Pt(core.Points(height))},
			DepthFormat: gpu.FormatDepth24Plus,
			OnReady: func(dev *gpu.Device) {
				if err := onReady(cx, dev); err != nil {
					initErr = err
				}
			},
			OnFrame: func(frame *gpu.Frame) {
				if initErr != nil {
					return
				}
				pass := frame.BeginRenderPass(gpu.RenderPassDesc{})
				if err := onDraw(pass); err != nil {
					initErr = err
				}
				pass.End()
				frame.Submit()
				drew = true
			},
		})
	}, opts...)
	app.Advance(16 * time.Millisecond)
	if initErr != nil {
		t.Fatalf("GPU init/draw error: %v", initErr)
	}
	if !drew {
		t.Fatal("gpu.View OnFrame did not execute")
	}
	img, err := app.GPUReadPixels("id:viewport")
	if err != nil {
		t.Fatalf("GPUReadPixels: %v", err)
	}
	return img
}

// TestLabel3DFixedSizeGolden renders two identical fixed-screen-size Label3Ds ("OK") at
// z = -3 (near) and z = -15 (5× farther) on both Full and NoGPUCompute profiles, asserting
// that their rendered pixel heights match and matching the golden image label3d_fixed_size.png.
func TestLabel3DFixedSizeGolden(t *testing.T) {
	const (
		width  = 240
		height = 180
	)
	font := makeTestSDFFont(t)

	renderProfile := func(t *testing.T, extraOpts ...nsgotest.Option) *image.RGBA {
		t.Helper()
		var (
			camBuf *render3d.CameraBuffer
			atlas  *render3d.GPUSDFTextAtlas
			batch  *render3d.GPUSDFTextBatch
			pipe   *gpu.Pipeline
		)
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 0}, math3d.DegToRad(55), float32(width)/float32(height), 0.1, 100)
		nearLabel := render3d.Label3D{
			Font:       font,
			Text:       "OK",
			Position:   math3d.Vec3{X: 0, Y: 0.7, Z: -3},
			ScreenSize: 32,
			AnchorX:    0.5,
			AnchorY:    0.5,
			Options: text.SDFOptions{
				Color:        core.RGB(0xf5f7fa),
				Outline:      0.10,
				OutlineColor: core.RGB(0x0b1628),
			},
		}
		farLabel := render3d.Label3D{
			Font:       font,
			Text:       "OK",
			Position:   math3d.Vec3{X: 0, Y: -3.5, Z: -15},
			ScreenSize: 32,
			AnchorX:    0.5,
			AnchorY:    0.5,
			Options: text.SDFOptions{
				Color:        core.RGB(0xffe066),
				Outline:      0.10,
				OutlineColor: core.RGB(0x0b1628),
			},
		}

		return renderGPUView(t, width, height, extraOpts, func(cx *core.Scope, dev *gpu.Device) error {
			var err error
			if camBuf, err = render3d.NewCameraBuffer(cx, dev); err != nil {
				return err
			}
			if atlas, err = render3d.NewGPUSDFTextAtlas(cx, dev, font, 0, render3d.GPUSDFTextAtlasOptions{}); err != nil {
				return err
			}
			if batch, err = render3d.NewGPUSDFTextBatch(cx, dev, render3d.GPUSDFTextBatchOptions{Capacity: 32}); err != nil {
				return err
			}
			pipe, err = render3d.NewSDFTextPipeline(cx, dev, camBuf.Layout(), atlas.Layout(), nil, render3d.SDFTextPipelineOptions{
				ColorFormat: dev.SurfaceFormat(),
				DepthFormat: gpu.FormatDepth24Plus,
				AlphaMode:   render3d.BillboardBlend,
			})
			return err
		}, func(pass *gpu.RenderPass) error {
			pass.ClearColor(core.RGB(0x1b263b))
			pass.ClearDepth(1.0)
			camBuf.WriteCamera(cam)
			var quads []text.WorldQuad
			quads = nearLabel.AppendQuads(quads, cam)
			quads = farLabel.AppendQuads(quads, cam)
			if err := batch.UploadQuads(quads, render3d.SDFTextUploadOptions{
				ViewportHeight: height,
				AlphaMode:      render3d.BillboardBlend,
			}); err != nil {
				return err
			}
			pass.SetPipeline(pipe)
			pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			atlas.Bind(pass)
			batch.Draw(pass)
			return nil
		})
	}

	measureBrightHeight := func(img *image.RGBA, yMin, yMax int) int {
		top, bot := yMax, yMin-1
		for y := yMin; y < yMax; y++ {
			for x := range img.Bounds().Dx() {
				c := img.RGBAAt(x, y)
				if c.R > 180 && c.G > 160 {
					if y < top {
						top = y
					}
					if y > bot {
						bot = y
					}
				}
			}
		}
		if bot < top {
			return 0
		}
		return bot - top + 1
	}

	profiles := []struct {
		name string
		opts []nsgotest.Option
	}{
		{"full", nil},
		{"webgl2-gles3", []nsgotest.Option{nsgotest.NoGPUCompute()}},
	}
	for _, p := range profiles {
		t.Run(p.name, func(t *testing.T) {
			img := renderProfile(t, p.opts...)
			nearH := measureBrightHeight(img, 0, height/2)
			farH := measureBrightHeight(img, height/2, height)
			if nearH < 12 || farH < 12 {
				t.Fatalf("fixed-size label heights too small: near=%d far=%d", nearH, farH)
			}
			diff := nearH - farH
			if diff < 0 {
				diff = -diff
			}
			if diff > 2 {
				t.Fatalf("fixed-size label heights differ despite constant ScreenSize: near(z=-3)=%dpx, far(z=-15)=%dpx", nearH, farH)
			}
			assertReference(t, "label3d_fixed_size", img)
		})
	}
}

func TestTextViewCarriesTheCameraWorldTextNeeds(t *testing.T) {
	if got := render3d.TextView(nil); got != (text.WorldView{}) {
		t.Fatalf("TextView(nil) = %+v, want the zero WorldView", got)
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 1, Y: 2, Z: 8}, math3d.DegToRad(60), 16.0/9, 0.1, 100)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	want := text.WorldView{ViewProj: cam.ViewProj(), Proj: cam.ProjMatrix(), Pos: cam.Pos, Forward: cam.Forward()}
	if got := render3d.TextView(cam); got != want {
		t.Fatalf("TextView(perspective) = %+v, want %+v", got, want)
	}
	ortho := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 10}, 20, 1, 0.1, 100)
	if got := render3d.TextView(ortho); !got.Orthographic || got.Forward != ortho.Forward() {
		t.Fatalf("TextView(orthographic) = %+v, want Orthographic with the camera's Forward", got)
	}
}
