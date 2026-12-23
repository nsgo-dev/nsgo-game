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

func TestBillboardBatchPacking(t *testing.T) {
	b := render3d.BillboardBatch{Instances: []render3d.BillboardInstance{{Center: math3d.Vec3{X: 1, Y: 2, Z: 3}, Size: math3d.Vec2{X: 2, Y: 1}, UVRect: [4]float32{0, 0, 1, 1}, Color: core.Color(0x112233ff), DepthTest: true}}}
	if err := b.Validate(); err != nil {
		t.Fatal(err)
	}
	x := render3d.AppendBillboardData(nil, b.Instances)
	if len(x) != render3d.BillboardInstanceStride {
		t.Fatal(len(x))
	}
	if x[48] != 0x11 || x[54] != 1 {
		t.Fatal("packed attributes missing")
	}
}

func TestBillboardBatchValidateRejectsInvalidPivotAndUV(t *testing.T) {
	cases := []render3d.BillboardInstance{
		{Pivot: math3d.Vec2{X: float32(math.Inf(1))}},
		{UVRect: [4]float32{0.2, 0, 0.1, 1}},
		{UVRect: [4]float32{0, 0, 1.1, 1}},
		{Mode: render3d.BillboardMode(99)},
		{Axis: math3d.Vec3{Y: float32(math.NaN())}},
	}
	for i, instance := range cases {
		if err := (render3d.BillboardBatch{Instances: []render3d.BillboardInstance{instance}}).Validate(); !errors.Is(err, render3d.ErrInvalidBillboard) {
			t.Errorf("case %d error = %v, want ErrInvalidBillboard", i, err)
		}
	}
}

func TestBillboardBatchQueueRouting(t *testing.T) {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 8}, math3d.DegToRad(60), 1, 0.1, 100)
	cutoutBatch := render3d.BillboardBatch{
		Instances: []render3d.BillboardInstance{
			{Center: math3d.Vec3{X: -1, Z: 0}, Size: math3d.Vec2{X: 1, Y: 1}, AlphaMode: render3d.BillboardCutout, AlphaCutoff: 0.5, DepthTest: true},
			{Center: math3d.Vec3{X: 0, Z: 0}, Size: math3d.Vec2{X: 1, Y: 1}, AlphaMode: render3d.BillboardHash, DepthTest: true},
		},
	}
	blendBatch := render3d.BillboardBatch{
		Instances: []render3d.BillboardInstance{
			{Center: math3d.Vec3{X: 1, Z: 0}, Size: math3d.Vec2{X: 1, Y: 1}, AlphaMode: render3d.BillboardBlend, DepthTest: true},
		},
	}
	if cutoutBatch.BlendMode() != render3d.BlendAlphaMask {
		t.Fatalf("cutoutBatch.BlendMode() = %v, want BlendAlphaMask", cutoutBatch.BlendMode())
	}
	if blendBatch.BlendMode() != render3d.BlendAlphaBlend {
		t.Fatalf("blendBatch.BlendMode() = %v, want BlendAlphaBlend", blendBatch.BlendMode())
	}

	var q render3d.Queue
	items := []render3d.DrawItem{
		cutoutBatch.DrawItem(render3d.DrawItem{ID: 1, PipelineID: 1, MaterialID: 1, MeshID: 1}),
		blendBatch.DrawItem(render3d.DrawItem{ID: 2, PipelineID: 2, MaterialID: 2, MeshID: 1}),
	}
	plan := q.Build(cam.ViewProj(), cam.Pos, items)
	if len(plan.Opaque) != 1 || plan.Opaque[0].ID != 1 || plan.Opaque[0].Blend != render3d.BlendAlphaMask {
		t.Fatalf("Queue Opaque = %+v, want cutout/hash batch ID 1", plan.Opaque)
	}
	if len(plan.Transparent) != 1 || plan.Transparent[0].ID != 2 || plan.Transparent[0].Blend != render3d.BlendAlphaBlend {
		t.Fatalf("Queue Transparent = %+v, want blend batch ID 2", plan.Transparent)
	}
}

func TestBillboardBatch5kZeroAllocs(t *testing.T) {
	const count = 5000
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	batch, err := render3d.NewGPUBillboardBatch(nil, dev, render3d.GPUBillboardBatchOptions{Capacity: count})
	if err != nil {
		t.Fatalf("NewGPUBillboardBatch: %v", err)
	}
	t.Cleanup(func() { _ = batch.Close() })

	instances := make([]render3d.BillboardInstance, count)
	for i := range instances {
		instances[i] = render3d.BillboardInstance{
			Center:      math3d.Vec3{X: float32(i%100) * 0.2, Y: float32(i/100) * 0.2, Z: -float32(i%50) - 2},
			Size:        math3d.Vec2{X: 0.5, Y: 0.5},
			UVRect:      [4]float32{0, 0, 1, 1},
			Color:       core.RGB(0x88ccff),
			AlphaMode:   render3d.BillboardCutout,
			AlphaCutoff: 0.5,
			DepthTest:   true,
			Mode:        render3d.BillboardViewPlane,
			Priority:    int32(i % 3),
		}
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 5}, math3d.DegToRad(60), 1, 0.1, 200)
	basis := render3d.CameraBasis{Pos: cam.Pos, Right: cam.Right(), Up: cam.Up(), Forward: cam.Forward()}

	// Warm up before measuring steady-state allocations.
	if err := batch.Upload(instances); err != nil {
		t.Fatal(err)
	}
	if err := batch.UploadSorted(instances, basis); err != nil {
		t.Fatal(err)
	}
	if batch.Count() != count {
		t.Fatalf("Count() = %d, want %d", batch.Count(), count)
	}

	if allocs := testing.AllocsPerRun(20, func() {
		_ = batch.Stage(instances)
	}); allocs != 0 {
		t.Fatalf("steady-state GPUBillboardBatch.Stage(5k) allocs = %.2f, want 0", allocs)
	}

	if allocs := testing.AllocsPerRun(20, func() {
		_ = batch.StageSorted(instances, basis)
	}); allocs != 0 {
		t.Fatalf("steady-state GPUBillboardBatch.StageSorted(5k) allocs = %.2f, want 0", allocs)
	}

	// Upload / UploadSorted only incur the single defensive slice copy inside gpu.Device.WriteBuffer.
	if allocs := testing.AllocsPerRun(20, func() {
		if err := batch.UploadSorted(instances, basis); err != nil {
			t.Fatal(err)
		}
	}); !(allocs <= 1) {
		t.Fatalf("steady-state GPUBillboardBatch.UploadSorted(5k) allocs = %.2f, want <= 1 (WriteBuffer copy)", allocs)
	}

	dst := make([]byte, 0, count*render3d.BillboardGPUInstanceStride)
	if allocs := testing.AllocsPerRun(20, func() {
		dst = render3d.AppendBillboardGPUData(dst[:0], instances)
	}); allocs != 0 {
		t.Fatalf("AppendBillboardGPUData(5k) allocs = %.2f, want 0", allocs)
	}
}

func TestBillboardBatchGPUErrors(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })
	texLayout, err := render3d.BillboardTextureBindGroupLayout(nil, dev)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = texLayout.Close() })

	if _, err := render3d.NewBillboardPipeline(nil, nil, camBuf.Layout(), texLayout, nil, render3d.BillboardPipelineOptions{}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("nil dev = %v, want ErrDeviceLost", err)
	}
	if _, err := render3d.NewBillboardPipeline(nil, dev, camBuf.Layout(), texLayout, nil, render3d.BillboardPipelineOptions{Shaded: true}); !errors.Is(err, gpu.ErrInvalidDescriptor) {
		t.Fatalf("shaded without lightLayout = %v, want ErrInvalidDescriptor", err)
	}
	if _, err := render3d.NewBillboardPipeline(nil, dev, camBuf.Layout(), texLayout, nil, render3d.BillboardPipelineOptions{AlphaMode: render3d.BillboardAlphaMode(9)}); !errors.Is(err, render3d.ErrInvalidBillboard) {
		t.Fatalf("bad alpha mode = %v, want ErrInvalidBillboard", err)
	}
	if _, err := render3d.NewGPUBillboardBatch(nil, nil, render3d.GPUBillboardBatchOptions{}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("NewGPUBillboardBatch(nil dev) = %v, want ErrDeviceLost", err)
	}

	// Nil receiver, 0-instance upload, dynamic grow, DrawRange overflow clamping, and idempotent Close.
	var nilBatch *render3d.GPUBillboardBatch
	if nilBatch.Valid() || nilBatch.Count() != 0 || nilBatch.Capacity() != 0 || nilBatch.ByteSize() != 0 || nilBatch.Stage(nil) != nil {
		t.Fatal("nil GPUBillboardBatch methods returned non-zero")
	}
	if err := nilBatch.Close(); err != nil {
		t.Fatalf("nil GPUBillboardBatch.Close() = %v", err)
	}
	nilBatch.Draw(nil)
	nilBatch.DrawRange(nil, 0, 1)

	batch, err := render3d.NewGPUBillboardBatch(nil, dev, render3d.GPUBillboardBatchOptions{Capacity: 2})
	if err != nil {
		t.Fatal(err)
	}
	if err := batch.Upload(nil); err != nil || batch.Count() != 0 {
		t.Fatalf("empty Upload = (%v, count=%d), want (nil, 0)", err, batch.Count())
	}
	insts := make([]render3d.BillboardInstance, 5)
	for i := range insts {
		insts[i] = render3d.BillboardInstance{Size: math3d.Vec2{X: 1, Y: 1}, UVRect: [4]float32{0, 0, 1, 1}}
	}
	if err := batch.Upload(insts); err != nil {
		t.Fatalf("growing Upload(5) failed: %v", err)
	}
	if batch.Count() != 5 || batch.Capacity() < 5 {
		t.Fatalf("after grow: count=%d cap=%d, want 5 / >=5", batch.Count(), batch.Capacity())
	}
	// Verify DrawRange handles uint32 overflow (first + count wrapping) safely without panic/OOB.
	frame := dev.BeginFrame(time.Time{})
	pass := frame.BeginRenderPass(gpu.RenderPassDesc{})
	pipe, err := render3d.NewBillboardPipeline(nil, dev, camBuf.Layout(), texLayout, nil, render3d.BillboardPipelineOptions{
		ColorFormat: dev.SurfaceFormat(),
		DepthFormat: gpu.FormatDepth24Plus,
		AlphaMode:   render3d.BillboardCutout,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pipe.Close() })
	defaults, err := render3d.NewMaterialDefaults(nil, dev, render3d.MaterialDefaultsOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = defaults.Close() })
	binding, err := render3d.NewBillboardTextureBinding(nil, dev, texLayout, defaults, nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = binding.Close() })
	pass.SetPipeline(pipe)
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	binding.Bind(pass)
	batch.DrawRange(pass, 1, math.MaxUint32)
	batch.DrawRange(pass, 10, 2) // first >= count -> no-op
	batch.DrawRange(pass, 0, 0)  // count == 0 -> no-op
	pass.End()
	frame.Submit()
	dev.EndFrame(frame)
	if err := sr.LastError(); err != nil {
		t.Fatalf("SoftwareRenderer DrawRange error: %v", err)
	}

	if err := batch.Close(); err != nil {
		t.Fatalf("first Close() = %v", err)
	}
	if err := batch.Close(); err != nil {
		t.Fatalf("second Close() = %v", err)
	}
	if batch.Valid() {
		t.Fatal("batch still Valid() after Close()")
	}
}

// TestBillboardAndLabelBehindWallGolden renders:
//   - an opaque gray 3D wall at z = -4 spanning x in [-2.2, 0.3],
//   - an orange billboard behind the wall at z = -6 crossing the wall's right edge (left half occluded, right half visible),
//   - a Label3D ("HI") behind the wall at z = -5.5 crossing the wall's right edge (left glyph occluded, right glyph visible),
//   - a cyan billboard in front of the wall at z = -2.5 (clearly drawing over the wall),
//   - a magenta badge behind the wall at z = -6 drawn with NoDepthTest: true (opting out of depth testing to draw over the wall).
//
// Verified on both Full and NoGPUCompute profiles against billboard_label_behind_wall.png.
func TestBillboardAndLabelBehindWallGolden(t *testing.T) {
	const (
		width  = 240
		height = 180
	)
	font := makeTestSDFFont(t)

	// Simple checkered billboard texture (opaque with crisp white border).
	bbTexImg := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	for y := range 32 {
		for x := range 32 {
			if x < 2 || x >= 30 || y < 2 || y >= 30 {
				bbTexImg.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
			} else if ((x/8)+(y/8))%2 == 0 {
				bbTexImg.SetNRGBA(x, y, color.NRGBA{R: 235, G: 235, B: 235, A: 255})
			} else {
				bbTexImg.SetNRGBA(x, y, color.NRGBA{R: 175, G: 175, B: 175, A: 255})
			}
		}
	}

	wallMesh := render3d.ColoredMesh{
		Positions: []math3d.Vec3{
			{X: -2.2, Y: -1.8, Z: -4.0},
			{X: 0.3, Y: -1.8, Z: -4.0},
			{X: 0.3, Y: 1.8, Z: -4.0},
			{X: -2.2, Y: 1.8, Z: -4.0},
		},
		Normals: []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:     []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}

	renderProfile := func(t *testing.T, extraOpts ...nsgotest.Option) *image.RGBA {
		t.Helper()
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 0}, math3d.DegToRad(55), float32(width)/float32(height), 0.1, 50)
		var (
			camBuf        *render3d.CameraBuffer
			defaults      *render3d.MaterialDefaults
			wallGPU       *render3d.GPUColoredMesh
			wallMat       *render3d.GPUUnlitMaterial
			wallPipe      *gpu.Pipeline
			bbTexLayout   *gpu.BindGroupLayout
			bbTex         *render3d.GPUTexture
			bbBind        *render3d.BillboardTextureBinding
			bbPipeDepth   *gpu.Pipeline
			bbPipeNoDepth *gpu.Pipeline
			bbDepthBatch  *render3d.GPUBillboardBatch
			bbNoDepBatch  *render3d.GPUBillboardBatch
			sdfAtlas      *render3d.GPUSDFTextAtlas
			sdfPipe       *gpu.Pipeline
			sdfBatch      *render3d.GPUSDFTextBatch
		)

		return renderGPUView(t, width, height, extraOpts, func(cx *core.Scope, dev *gpu.Device) error {
			var err error
			if camBuf, err = render3d.NewCameraBuffer(cx, dev); err != nil {
				return err
			}
			if defaults, err = render3d.NewMaterialDefaults(cx, dev, render3d.MaterialDefaultsOptions{}); err != nil {
				return err
			}
			if wallGPU, err = render3d.UploadColoredMesh(cx, dev, wallMesh, render3d.MeshUpload{Label: "wall"}); err != nil {
				return err
			}
			wm := render3d.DefaultUnlitMaterial()
			wm.BaseColorFactor = [4]float32{0.20, 0.24, 0.30, 1.0}
			if wallMat, err = render3d.NewGPUUnlitMaterial(cx, dev, defaults, wm, render3d.MaterialUpload{Label: "wall"}); err != nil {
				return err
			}
			if wallPipe, err = render3d.NewUnlitPipeline(cx, dev, camBuf.Layout(), defaults.UnlitLayout(), render3d.UnlitPipelineOptions{
				ColorFormat: dev.SurfaceFormat(),
				DepthFormat: gpu.FormatDepth24Plus,
				AlphaMode:   render3d.AlphaOpaque,
			}); err != nil {
				return err
			}
			if bbTexLayout, err = render3d.BillboardTextureBindGroupLayout(cx, dev); err != nil {
				return err
			}
			if bbTex, err = render3d.UploadTexture(cx, dev, bbTexImg, render3d.TextureUpload{Label: "bb", SRGB: true}); err != nil {
				return err
			}
			if bbBind, err = render3d.NewBillboardTextureBinding(cx, dev, bbTexLayout, defaults, bbTex, nil, "bb"); err != nil {
				return err
			}
			if bbPipeDepth, err = render3d.NewBillboardPipeline(cx, dev, camBuf.Layout(), bbTexLayout, nil, render3d.BillboardPipelineOptions{
				ColorFormat: dev.SurfaceFormat(),
				DepthFormat: gpu.FormatDepth24Plus,
				AlphaMode:   render3d.BillboardCutout,
			}); err != nil {
				return err
			}
			if bbPipeNoDepth, err = render3d.NewBillboardPipeline(cx, dev, camBuf.Layout(), bbTexLayout, nil, render3d.BillboardPipelineOptions{
				ColorFormat: dev.SurfaceFormat(),
				DepthFormat: gpu.FormatDepth24Plus,
				AlphaMode:   render3d.BillboardBlend,
				NoDepthTest: true,
			}); err != nil {
				return err
			}
			if bbDepthBatch, err = render3d.NewGPUBillboardBatch(cx, dev, render3d.GPUBillboardBatchOptions{Capacity: 16}); err != nil {
				return err
			}
			if bbNoDepBatch, err = render3d.NewGPUBillboardBatch(cx, dev, render3d.GPUBillboardBatchOptions{Capacity: 8}); err != nil {
				return err
			}
			if sdfAtlas, err = render3d.NewGPUSDFTextAtlas(cx, dev, font, 0, render3d.GPUSDFTextAtlasOptions{}); err != nil {
				return err
			}
			if sdfPipe, err = render3d.NewSDFTextPipeline(cx, dev, camBuf.Layout(), sdfAtlas.Layout(), nil, render3d.SDFTextPipelineOptions{
				ColorFormat: dev.SurfaceFormat(),
				DepthFormat: gpu.FormatDepth24Plus,
				AlphaMode:   render3d.BillboardBlend,
			}); err != nil {
				return err
			}
			sdfBatch, err = render3d.NewGPUSDFTextBatch(cx, dev, render3d.GPUSDFTextBatchOptions{Capacity: 32})
			return err
		}, func(pass *gpu.RenderPass) error {
			pass.ClearColor(core.RGB(0x101824))
			pass.ClearDepth(1.0)
			camBuf.WriteCamera(cam)

			// 1. Draw opaque 3D wall at z = -4.
			pass.SetPipeline(wallPipe)
			pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			wallMat.Bind(pass)
			wallGPU.Draw(pass)

			// 2. Depth-tested billboards: orange behind wall (partially occluded), cyan in front of wall.
			if err := bbDepthBatch.Upload([]render3d.BillboardInstance{
				{
					Center:      math3d.Vec3{X: 0.45, Y: -0.6, Z: -6.0},
					Size:        math3d.Vec2{X: 2.6, Y: 1.6},
					UVRect:      [4]float32{0, 0, 1, 1},
					Color:       core.RGB(0xff7b00),
					AlphaMode:   render3d.BillboardCutout,
					AlphaCutoff: 0.5,
					DepthTest:   true,
				},
				{
					Center:      math3d.Vec3{X: -0.85, Y: -0.45, Z: -2.5},
					Size:        math3d.Vec2{X: 0.85, Y: 0.85},
					UVRect:      [4]float32{0, 0, 1, 1},
					Color:       core.RGB(0x00d9ff),
					AlphaMode:   render3d.BillboardCutout,
					AlphaCutoff: 0.5,
					DepthTest:   true,
				},
			}); err != nil {
				return err
			}
			pass.SetPipeline(bbPipeDepth)
			pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			bbBind.Bind(pass)
			bbDepthBatch.Draw(pass)

			// 3. Depth-tested Label3D ("HI") behind the wall at z = -5.5 crossing x = 0.3:
			//    left stem of 'H' lies behind the wall (occluded), crossbar + right stem + 'I' stick out (visible).
			label := render3d.Label3D{
				Font:     font,
				Text:     "HI",
				Position: math3d.Vec3{X: 0.72, Y: 0.9, Z: -5.5},
				Size:     1.3,
				AnchorX:  0.5,
				AnchorY:  0.5,
				Options: text.SDFOptions{
					Color:        core.RGB(0x70ff70),
					Outline:      0.08,
					OutlineColor: core.RGB(0x081808),
				},
			}
			quads := label.AppendQuads(nil, cam)
			if err := sdfBatch.UploadQuads(quads, render3d.SDFTextUploadOptions{
				AlphaMode: render3d.BillboardBlend,
			}); err != nil {
				return err
			}
			pass.SetPipeline(sdfPipe)
			pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			sdfAtlas.Bind(pass)
			sdfBatch.Draw(pass)

			// 4. Depth-test opt-out badge behind the wall at z = -6 draws ON TOP of the wall.
			if err := bbNoDepBatch.Upload([]render3d.BillboardInstance{
				{
					Center:    math3d.Vec3{X: -1.3, Y: 1.2, Z: -6.0},
					Size:      math3d.Vec2{X: 1.1, Y: 0.7},
					UVRect:    [4]float32{0, 0, 1, 1},
					Color:     core.RGB(0xff33cc),
					AlphaMode: render3d.BillboardBlend,
					DepthTest: false,
				},
			}); err != nil {
				return err
			}
			pass.SetPipeline(bbPipeNoDepth)
			pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			bbBind.Bind(pass)
			bbNoDepBatch.Draw(pass)
			return nil
		})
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

			// Verify wall color occludes the left half of the behind-wall orange billboard & label.
			// Wall sits at x in [-2.2, 0.3] at z = -4; right edge projects around x ~ 133px.
			var orangeRight, greenLabelRight, cyanFront, magentaOverlay int
			var orangeOccludedLeak, greenOccludedLeak int
			for y := range height {
				for x := range width {
					c := img.RGBAAt(x, y)
					isOrange := c.R > 160 && c.G > 60 && c.G < 160 && c.B < 40
					isGreen := c.G > 160 && c.R < 140 && c.B < 140
					isCyan := c.B > 160 && c.G > 140 && c.R < 50
					isMagenta := c.R > 160 && c.B > 120 && c.G < 90
					if isOrange {
						if x > 135 {
							orangeRight++
						} else if x < 125 && y > 95 {
							orangeOccludedLeak++
						}
					}
					if isGreen {
						if x > 135 {
							greenLabelRight++
						} else if x < 125 {
							greenOccludedLeak++
						}
					}
					if isCyan {
						cyanFront++
					}
					if isMagenta {
						magentaOverlay++
					}
				}
			}
			if orangeRight < 100 {
				t.Errorf("visible half of behind-wall billboard too small: %d pixels", orangeRight)
			}
			if orangeOccludedLeak != 0 {
				t.Errorf("behind-wall billboard leaked %d pixels through opaque wall", orangeOccludedLeak)
			}
			if greenLabelRight < 20 {
				t.Errorf("visible half of behind-wall Label3D too small: %d pixels", greenLabelRight)
			}
			if greenOccludedLeak != 0 {
				t.Errorf("behind-wall Label3D leaked %d pixels through opaque wall", greenOccludedLeak)
			}
			if cyanFront < 100 {
				t.Errorf("in-front billboard pixels = %d, want > 100", cyanFront)
			}
			if magentaOverlay < 50 {
				t.Errorf("NoDepthTest badge over wall pixels = %d, want > 50", magentaOverlay)
			}
			assertReference(t, "billboard_label_behind_wall", img)
		})
	}
}
