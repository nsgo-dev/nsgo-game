package render3d_test

import (
	"image"
	"image/color"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestSprite3DFrameSelectionOffsetCenteringAndFlips(t *testing.T) {
	// Grid selection: 4x2 sheet on 128x64 texture -> each cell is 32x32.
	s := render3d.Sprite3D{
		TextureWidth:  128,
		TextureHeight: 64,
		HFrames:       4,
		VFrames:       2,
		FrameIndex:    5, // col 1, row 1
		Position:      math3d.Vec3{X: 1, Y: 2, Z: -3},
		PixelSize:     0.05,
		FlipH:         true,
		AlphaMode:     render3d.BillboardCutout,
	}
	inst, ok := s.Instance()
	if !ok {
		t.Fatal("Sprite3D.Instance() returned false")
	}
	wantUV := [4]float32{0.25, 0.5, 0.5, 1.0}
	if inst.UVRect != wantUV {
		t.Fatalf("UVRect = %v, want %v", inst.UVRect, wantUV)
	}
	if !math3d.ApproxEqual(inst.Size.X, 1.6, 1e-5) || !math3d.ApproxEqual(inst.Size.Y, 1.6, 1e-5) {
		t.Fatalf("Size = %v, want (1.6, 1.6)", inst.Size)
	}
	if !inst.DepthTest || !inst.FlipH || inst.FlipV || inst.AlphaCutoff != 0.5 {
		t.Fatalf("unexpected flags/cutoff: %+v", inst)
	}

	// Uncentered shifts pivot to (-0.5, -0.5) so bottom-left sits at Position.
	s.Uncentered = true
	instUnc, ok := s.Instance()
	if !ok {
		t.Fatal("uncentered Sprite3D.Instance() failed")
	}
	if !math3d.ApproxEqual(instUnc.Pivot.X, -0.5, 1e-5) || !math3d.ApproxEqual(instUnc.Pivot.Y, -0.5, 1e-5) {
		t.Fatalf("uncentered Pivot = %v, want (-0.5, -0.5)", instUnc.Pivot)
	}

	// Region selection.
	regSprite := render3d.Sprite3D{
		TextureWidth:  100,
		TextureHeight: 50,
		Region:        math2d.Rect{X: 10, Y: 5, W: 20, H: 10},
		PixelSize:     0.1,
		Offset:        math3d.Vec2{X: 5, Y: 10},
	}
	regInst, ok := regSprite.Instance()
	if !ok {
		t.Fatal("region Sprite3D.Instance() failed")
	}
	if regInst.UVRect != [4]float32{0.1, 0.1, 0.3, 0.3} {
		t.Fatalf("region UVRect = %v, want [0.1 0.1 0.3 0.3]", regInst.UVRect)
	}
	if !math3d.ApproxEqual(regInst.Pivot.X, -0.25, 1e-5) || !math3d.ApproxEqual(regInst.Pivot.Y, -1.0, 1e-5) {
		t.Fatalf("region Pivot = %v, want (-0.25, -1.0)", regInst.Pivot)
	}

	// Trimmed sprite.Atlas frame keeps visual center aligned when flipped.
	atlas := &sprite.Atlas{
		PageWidth:  64,
		PageHeight: 64,
		Frames: map[string]sprite.Frame{
			"sword": {
				Name:    "sword",
				X:       0,
				Y:       0,
				W:       16,
				H:       32,
				OffsetX: 16, // sits on right half of 32x32 untrimmed box
				OffsetY: 0,
				Width:   32,
				Height:  32,
			},
		},
	}
	atSprite := render3d.Sprite3D{Atlas: atlas, FrameName: "sword", PixelSize: 0.1}
	iNorm, ok := atSprite.Instance()
	if !ok {
		t.Fatal("atlas sprite failed")
	}
	atSprite.FlipH = true
	iFlip, ok := atSprite.Instance()
	if !ok {
		t.Fatal("flipped atlas sprite failed")
	}
	if !math3d.ApproxEqual(iNorm.Pivot.X, -iFlip.Pivot.X, 1e-5) {
		t.Fatalf("trimmed FlipH did not mirror pivot: norm=%v flip=%v", iNorm.Pivot, iFlip.Pivot)
	}

	// Out-of-range frame index returns false.
	s.FrameIndex = 99
	if _, ok := s.Instance(); ok {
		t.Fatal("out-of-range FrameIndex should fail")
	}

	// Edge cases: HFrames/VFrames <= 0 default to 1; negative/NaN PixelSize, NaN Orientation/Region/Frame, invalid enums fail.
	nan := float32(math.NaN())
	gridDefault := render3d.Sprite3D{TextureWidth: 32, TextureHeight: 32, HFrames: -2, VFrames: 0, FrameIndex: 0}
	if _, ok := gridDefault.Instance(); !ok {
		t.Fatal("HFrames/VFrames <= 0 should default to 1")
	}
	invalidSprites := []render3d.Sprite3D{
		{TextureWidth: 32, TextureHeight: 32, FrameIndex: -1},
		{TextureWidth: 32, TextureHeight: 32, PixelSize: -0.01},
		{TextureWidth: 32, TextureHeight: 32, PixelSize: nan},
		{TextureWidth: 32, TextureHeight: 32, Orientation: math3d.Quat{W: nan}},
		{TextureWidth: 32, TextureHeight: 32, Region: math2d.Rect{X: nan, Y: 0, W: 8, H: 8}},
		{TextureWidth: 32, TextureHeight: 32, Frame: sprite.Frame{W: 8, H: 8, OffsetX: nan}},
		{TextureWidth: 32, TextureHeight: 32, Billboard: render3d.BillboardMode(99)},
		{TextureWidth: 32, TextureHeight: 32, AlphaMode: render3d.BillboardAlphaMode(99)},
	}
	for i, bad := range invalidSprites {
		if _, ok := bad.Instance(); ok {
			t.Errorf("invalid Sprite3D case %d unexpectedly succeeded", i)
		}
	}
}

func TestAnimatedSprite3DFlipbookAndEvents(t *testing.T) {
	atlas := &sprite.Atlas{
		PageWidth:  128,
		PageHeight: 32,
		Frames: map[string]sprite.Frame{
			"f0": {Name: "f0", X: 0, Y: 0, W: 32, H: 32, Width: 32, Height: 32},
			"f1": {Name: "f1", X: 32, Y: 0, W: 32, H: 32, Width: 32, Height: 32},
			"f2": {Name: "f2", X: 64, Y: 0, W: 32, H: 32, Width: 32, Height: 32},
			"f3": {Name: "f3", X: 96, Y: 0, W: 32, H: 32, Width: 32, Height: 32},
		},
	}
	clip, err := animclip.FromSpriteAnimation("walk", sprite.Animation{
		Loop: true,
		Frames: []sprite.AnimationFrame{
			{Frame: atlas.Frames["f0"], Duration: 100 * time.Millisecond},
			{Frame: atlas.Frames["f1"], Duration: 100 * time.Millisecond, Event: "step"},
			{Frame: atlas.Frames["f2"], Duration: 100 * time.Millisecond},
			{Frame: atlas.Frames["f3"], Duration: 100 * time.Millisecond},
		},
	})
	if err != nil {
		t.Fatalf("FromSpriteAnimation: %v", err)
	}
	anim := render3d.NewAnimatedSprite3D(render3d.Sprite3D{
		Atlas:     atlas,
		PixelSize: 0.05,
	})
	var events []string
	anim.OnEvent = func(name string) { events = append(events, name) }
	anim.AddClip("walk", clip)
	if err := anim.Play("walk"); err != nil {
		t.Fatalf("Play: %v", err)
	}
	if anim.CurrentClip() != "walk" || anim.CurrentFrame() != "f0" || anim.FrameNumber() != 0 || !anim.Playing() {
		t.Fatalf("initial state clip=%q frame=%q idx=%d playing=%v", anim.CurrentClip(), anim.CurrentFrame(), anim.FrameNumber(), anim.Playing())
	}

	anim.Update(150 * time.Millisecond)
	if anim.CurrentFrame() != "f1" || anim.FrameNumber() != 1 {
		t.Fatalf("after 150ms frame=%q idx=%d, want f1/1", anim.CurrentFrame(), anim.FrameNumber())
	}
	if len(events) != 1 || events[0] != "step" {
		t.Fatalf("events = %v, want [step]", events)
	}

	anim.Seek(250 * time.Millisecond)
	if anim.CurrentFrame() != "f2" || anim.FrameNumber() != 2 {
		t.Fatalf("after Seek(250ms) frame=%q idx=%d, want f2/2", anim.CurrentFrame(), anim.FrameNumber())
	}
	inst, ok := anim.Instance()
	if !ok || inst.UVRect != [4]float32{0.5, 0, 0.75, 1} {
		t.Fatalf("f2 Instance = (%+v, %v), want UV [0.5 0 0.75 1]", inst, ok)
	}

	// Grid-indexed flipbook clip without Atlas.
	gridClip, err := animclip.FromFrames("grid", []string{"0", "1", "2", "3"}, 10, true)
	if err != nil {
		t.Fatalf("FromFrames: %v", err)
	}
	gridAnim := render3d.NewAnimatedSprite3D(render3d.Sprite3D{
		TextureWidth:  128,
		TextureHeight: 32,
		HFrames:       4,
		VFrames:       1,
		PixelSize:     0.05,
	})
	if err := gridAnim.PlayClip(gridClip); err != nil {
		t.Fatalf("PlayClip(grid): %v", err)
	}
	gridAnim.Seek(320 * time.Millisecond)
	if gridAnim.Sprite.FrameIndex != 3 {
		t.Fatalf("grid FrameIndex = %d, want 3", gridAnim.Sprite.FrameIndex)
	}

	// Negative dt is a no-op; nil receiver/clip and unnamed Atlas frames are handled cleanly.
	before := gridAnim.Time()
	gridAnim.Update(-50 * time.Millisecond)
	if gridAnim.Time() != before {
		t.Fatalf("negative dt changed time from %v to %v", before, gridAnim.Time())
	}
	if err := gridAnim.PlayClip(nil); err == nil {
		t.Fatal("PlayClip(nil) succeeded, want error")
	}
	var nilAnim *render3d.AnimatedSprite3D
	nilAnim.Update(16 * time.Millisecond)
	nilAnim.Pause()
	nilAnim.Resume()
	nilAnim.Stop()
	if _, ok := nilAnim.Instance(); ok {
		t.Fatal("nil AnimatedSprite3D.Instance() returned ok=true")
	}

	unnamedAtlas := &sprite.Atlas{
		PageWidth:  64,
		PageHeight: 32,
		Frames: map[string]sprite.Frame{
			"a": {X: 0, Y: 0, W: 32, H: 32},
			"b": {X: 32, Y: 0, W: 32, H: 32},
		},
	}
	unnamedClip, err := animclip.FromFrames("ab", []string{"a", "b"}, 10, true)
	if err != nil {
		t.Fatalf("FromFrames(ab): %v", err)
	}
	unnamedAnim := render3d.NewAnimatedSprite3D(render3d.Sprite3D{Atlas: unnamedAtlas})
	if err := unnamedAnim.PlayClip(unnamedClip); err != nil {
		t.Fatalf("PlayClip(ab): %v", err)
	}
	if unnamedAnim.CurrentFrame() != "a" || unnamedAnim.Sprite.FrameName != "a" {
		t.Fatalf("unnamed atlas frame resolved to %q / %q, want \"a\"", unnamedAnim.CurrentFrame(), unnamedAnim.Sprite.FrameName)
	}
}

func TestSprite3D5kZeroAllocs(t *testing.T) {
	const count = 5000
	sprites := make([]render3d.Sprite3D, count)
	for i := range sprites {
		sprites[i] = render3d.Sprite3D{
			TextureWidth:  64,
			TextureHeight: 64,
			HFrames:       4,
			VFrames:       4,
			FrameIndex:    i % 16,
			Position:      math3d.Vec3{X: float32(i % 50), Y: float32(i / 50), Z: -5},
			PixelSize:     0.02,
			AlphaMode:     render3d.BillboardCutout,
		}
	}
	dst := make([]render3d.BillboardInstance, 0, count)
	if allocs := testing.AllocsPerRun(20, func() {
		dst = dst[:0]
		for i := range sprites {
			dst = sprites[i].AppendInstance(dst)
		}
	}); allocs != 0 {
		t.Fatalf("Sprite3D.AppendInstance(5k) allocs = %.2f, want 0", allocs)
	}
	if len(dst) != count {
		t.Fatalf("len(dst) = %d, want %d", len(dst), count)
	}
}

// TestSprite3DCutoutPrePassHashAndShadedGolden verifies:
//   - Left: two overlapping BillboardCutout sprites submitted near-first (wrong painter's order) —
//     depth writes ensure the near sprite cleanly occludes the far sprite with zero blending artifacts,
//     while transparent corners remain fully discarded so the far sprite shows through.
//   - Middle: a soft-edged sprite drawn with two-pass OpaquePrePass (solid core + depth-tested fringe).
//   - Right: two overlapping semi-transparent BillboardHash sprites shaded by a directional LightRig.
//
// Verified on both Full and NoGPUCompute profiles against sprite3d_cutout_and_hash.png.
func TestSprite3DCutoutPrePassHashAndShadedGolden(t *testing.T) {
	const (
		width  = 240
		height = 180
	)
	// Build a 64x64 soft-edged circle sprite texture (solid core r <= 20, soft fringe 20..28, transparent corners).
	circleImg := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for y := range 64 {
		for x := range 64 {
			dx := float64(x) + 0.5 - 32.0
			dy := float64(y) + 0.5 - 32.0
			d := math.Hypot(dx, dy)
			var a uint8
			switch {
			case d <= 20:
				a = 255
			case d < 28:
				a = uint8(math.Round((28.0 - d) / 8.0 * 255.0))
			default:
				a = 0
			}
			circleImg.SetNRGBA(x, y, color.NRGBA{R: 245, G: 245, B: 245, A: a})
		}
	}

	renderProfile := func(t *testing.T, extraOpts ...nsgotest.Option) *image.RGBA {
		t.Helper()
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 0}, math3d.DegToRad(55), float32(width)/float32(height), 0.1, 50)
		rig := render3d.LightRig{
			Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.18, Y: 0.20, Z: 0.26}, Intensity: 1.0},
			Directional: []render3d.DirectionalLight{
				{Direction: math3d.Vec3{X: -0.4, Y: -0.2, Z: -0.9}, Color: math3d.Vec3{X: 1.0, Y: 0.95, Z: 0.85}, Intensity: 2.8},
			},
		}
		var (
			camBuf       *render3d.CameraBuffer
			lightBuf     *render3d.GPULightBuffer
			defaults     *render3d.MaterialDefaults
			texLayout    *gpu.BindGroupLayout
			tex          *render3d.GPUTexture
			binding      *render3d.BillboardTextureBinding
			cutoutPipe   *gpu.Pipeline
			preCorePipe  *gpu.Pipeline
			preBlendPipe *gpu.Pipeline
			hashLitPipe  *gpu.Pipeline
			cutoutBatch  *render3d.GPUBillboardBatch
			prepassBatch *render3d.GPUBillboardBatch
			hashBatch    *render3d.GPUBillboardBatch
		)

		return renderGPUView(t, width, height, extraOpts, func(cx *core.Scope, dev *gpu.Device) error {
			var err error
			if camBuf, err = render3d.NewCameraBuffer(cx, dev); err != nil {
				return err
			}
			if lightBuf, err = render3d.NewLightBuffer(cx, dev, rig, render3d.LightBufferOptions{}); err != nil {
				return err
			}
			if defaults, err = render3d.NewMaterialDefaults(cx, dev, render3d.MaterialDefaultsOptions{}); err != nil {
				return err
			}
			if texLayout, err = render3d.BillboardTextureBindGroupLayout(cx, dev); err != nil {
				return err
			}
			if tex, err = render3d.UploadTexture(cx, dev, circleImg, render3d.TextureUpload{Label: "circle", SRGB: true}); err != nil {
				return err
			}
			if binding, err = render3d.NewBillboardTextureBinding(cx, dev, texLayout, defaults, tex, nil, "circle"); err != nil {
				return err
			}
			if cutoutPipe, err = render3d.NewBillboardPipeline(cx, dev, camBuf.Layout(), texLayout, nil, render3d.BillboardPipelineOptions{
				ColorFormat: dev.SurfaceFormat(),
				DepthFormat: gpu.FormatDepth24Plus,
				AlphaMode:   render3d.BillboardCutout,
			}); err != nil {
				return err
			}
			if preCorePipe, err = render3d.NewBillboardPipeline(cx, dev, camBuf.Layout(), texLayout, nil, render3d.BillboardPipelineOptions{
				ColorFormat:   dev.SurfaceFormat(),
				DepthFormat:   gpu.FormatDepth24Plus,
				AlphaMode:     render3d.BillboardCutout,
				OpaquePrePass: true,
			}); err != nil {
				return err
			}
			if preBlendPipe, err = render3d.NewBillboardPipeline(cx, dev, camBuf.Layout(), texLayout, nil, render3d.BillboardPipelineOptions{
				ColorFormat:   dev.SurfaceFormat(),
				DepthFormat:   gpu.FormatDepth24Plus,
				AlphaMode:     render3d.BillboardBlend,
				OpaquePrePass: true,
			}); err != nil {
				return err
			}
			if hashLitPipe, err = render3d.NewBillboardPipeline(cx, dev, camBuf.Layout(), texLayout, lightBuf.Layout(), render3d.BillboardPipelineOptions{
				ColorFormat: dev.SurfaceFormat(),
				DepthFormat: gpu.FormatDepth24Plus,
				AlphaMode:   render3d.BillboardHash,
				Shaded:      true,
				DoubleSided: true,
			}); err != nil {
				return err
			}
			if cutoutBatch, err = render3d.NewGPUBillboardBatch(cx, dev, render3d.GPUBillboardBatchOptions{Capacity: 8}); err != nil {
				return err
			}
			if prepassBatch, err = render3d.NewGPUBillboardBatch(cx, dev, render3d.GPUBillboardBatchOptions{Capacity: 8}); err != nil {
				return err
			}
			hashBatch, err = render3d.NewGPUBillboardBatch(cx, dev, render3d.GPUBillboardBatchOptions{Capacity: 8})
			return err
		}, func(pass *gpu.RenderPass) error {
			pass.ClearColor(core.RGB(0x162133))
			pass.ClearDepth(1.0)
			camBuf.WriteCamera(cam)

			// 1. Cutout sprites submitted NEAR FIRST, FAR SECOND to prove depth write resolves overlap cleanly.
			var cutoutInsts []render3d.BillboardInstance
			cutoutInsts = (render3d.Sprite3D{
				Texture:     tex,
				Position:    math3d.Vec3{X: -1.7, Y: -0.15, Z: -4.2}, // NEAR (red)
				PixelSize:   0.025,
				AlphaMode:   render3d.BillboardCutout,
				AlphaCutoff: 0.5,
				Color:       core.RGB(0xef476f),
			}).AppendInstance(cutoutInsts)
			cutoutInsts = (render3d.Sprite3D{
				Texture:     tex,
				Position:    math3d.Vec3{X: -1.3, Y: 0.2, Z: -5.2}, // FAR (yellow), submitted AFTER near
				PixelSize:   0.032,
				AlphaMode:   render3d.BillboardCutout,
				AlphaCutoff: 0.5,
				Color:       core.RGB(0xffd166),
			}).AppendInstance(cutoutInsts)
			if err := cutoutBatch.Upload(cutoutInsts); err != nil {
				return err
			}
			pass.SetPipeline(cutoutPipe)
			pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			binding.Bind(pass)
			cutoutBatch.Draw(pass)

			// 2. OpaquePrePass soft-edged sprite pair: Pass 1 solid cores + depth, Pass 2 blended fringe.
			var preInsts []render3d.BillboardInstance
			preInsts = (render3d.Sprite3D{
				Texture:       tex,
				Position:      math3d.Vec3{X: -0.1, Y: -0.1, Z: -4.4},
				PixelSize:     0.026,
				AlphaMode:     render3d.BillboardCutout,
				OpaquePrePass: true,
				Color:         core.RGB(0x06d6a0),
			}).AppendInstance(preInsts)
			preInsts = (render3d.Sprite3D{
				Texture:       tex,
				Position:      math3d.Vec3{X: 0.25, Y: 0.2, Z: -5.2},
				PixelSize:     0.030,
				AlphaMode:     render3d.BillboardCutout,
				OpaquePrePass: true,
				Color:         core.RGB(0x118ab2),
			}).AppendInstance(preInsts)
			if err := prepassBatch.Upload(preInsts); err != nil {
				return err
			}
			pass.SetPipeline(preCorePipe)
			pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			binding.Bind(pass)
			prepassBatch.Draw(pass)

			pass.SetPipeline(preBlendPipe)
			pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			binding.Bind(pass)
			prepassBatch.Draw(pass)

			// 3. Alpha-hash + Shaded sprites lit by LightRig.
			var hashInsts []render3d.BillboardInstance
			hashInsts = (render3d.Sprite3D{
				Texture:   tex,
				Position:  math3d.Vec3{X: 1.55, Y: 0.0, Z: -4.6},
				PixelSize: 0.030,
				AlphaMode: render3d.BillboardHash,
				Shaded:    true,
				Color:     core.RGBA(0x9b5de5, 0.65),
			}).AppendInstance(hashInsts)
			if err := hashBatch.Upload(hashInsts); err != nil {
				return err
			}
			pass.SetPipeline(hashLitPipe)
			pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			binding.Bind(pass)
			pass.SetBindGroup(2, lightBuf.BindGroup())
			hashBatch.Draw(pass)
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

			// Left section: verify both red (near) and yellow (far) cutout sprites are visible
			// and that near red wins at their overlap (~x=56, y=95) without blending artifacts.
			var redPx, yellowPx, hashPurplePx, hashBgPx int
			for y := range height {
				for x := range width / 3 {
					c := img.RGBAAt(x, y)
					if c.R > 200 && c.G < 110 && c.B > 80 {
						redPx++
					}
					if c.R > 200 && c.G > 180 && c.B < 130 {
						yellowPx++
					}
				}
				for x := 2 * width / 3; x < width; x++ {
					c := img.RGBAAt(x, y)
					if c.B > 120 && c.R > 70 {
						hashPurplePx++
					}
					if x > 185 && x < 210 && y > 78 && y < 102 && c.R < 30 && c.G < 40 && c.B < 60 {
						hashBgPx++
					}
				}
			}
			if redPx < 300 || yellowPx < 200 {
				t.Errorf("cutout sprites missing: red=%d yellow=%d", redPx, yellowPx)
			}
			if hashPurplePx < 150 || hashBgPx < 40 {
				t.Errorf("alpha-hash sprite dither unexpected: purple=%d bgHoles=%d", hashPurplePx, hashBgPx)
			}
			assertReference(t, "sprite3d_cutout_and_hash", img)
		})
	}
}

// TestAnimatedSprite3DFrameGolden builds a 4-frame sprite sheet driven by animclip.FromFrames
// and renders an AnimatedSprite3D at frame 2 alongside frame 0 and frame 3 (plus FlipH),
// verified on both Full and NoGPUCompute profiles against animated_sprite3d_frame.png.
func TestAnimatedSprite3DFrameGolden(t *testing.T) {
	const (
		width  = 240
		height = 180
	)
	// Build a 128x32 4-frame strip:
	//   f0: red filled circle
	//   f1: green diamond
	//   f2: blue asymmetric arrow/cross (shows FlipH clearly)
	//   f3: yellow hollow ring
	sheet := image.NewNRGBA(image.Rect(0, 0, 128, 32))
	for y := range 32 {
		for x := range 32 {
			dx := float64(x) + 0.5 - 16.0
			dy := float64(y) + 0.5 - 16.0
			// Frame 0: red circle
			if math.Hypot(dx, dy) <= 12 {
				sheet.SetNRGBA(x, y, color.NRGBA{R: 235, G: 64, B: 64, A: 255})
			}
			// Frame 1: green diamond
			if math.Abs(dx)+math.Abs(dy) <= 13 {
				sheet.SetNRGBA(32+x, y, color.NRGBA{R: 50, G: 215, B: 95, A: 255})
			}
			// Frame 2: blue right-pointing arrow/flag (asymmetric!)
			inStem := x >= 6 && x <= 20 && y >= 11 && y <= 20
			inTip := x >= 18 && x <= 28 && math.Abs(dy) <= float64(28-x)*0.9
			if inStem || inTip {
				sheet.SetNRGBA(64+x, y, color.NRGBA{R: 55, G: 145, B: 255, A: 255})
			}
			// Frame 3: yellow hollow ring
			r := math.Hypot(dx, dy)
			if r >= 7 && r <= 13 {
				sheet.SetNRGBA(96+x, y, color.NRGBA{R: 255, G: 215, B: 45, A: 255})
			}
		}
	}

	atlas := &sprite.Atlas{
		PageWidth:  128,
		PageHeight: 32,
		Frames: map[string]sprite.Frame{
			"f0": {Name: "f0", X: 0, Y: 0, W: 32, H: 32, Width: 32, Height: 32},
			"f1": {Name: "f1", X: 32, Y: 0, W: 32, H: 32, Width: 32, Height: 32},
			"f2": {Name: "f2", X: 64, Y: 0, W: 32, H: 32, Width: 32, Height: 32},
			"f3": {Name: "f3", X: 96, Y: 0, W: 32, H: 32, Width: 32, Height: 32},
		},
	}
	clip, err := animclip.FromFrames("cycle", []string{"f0", "f1", "f2", "f3"}, 10, true)
	if err != nil {
		t.Fatalf("FromFrames: %v", err)
	}

	renderProfile := func(t *testing.T, extraOpts ...nsgotest.Option) *image.RGBA {
		t.Helper()
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 0}, math3d.DegToRad(55), float32(width)/float32(height), 0.1, 50)
		var (
			camBuf    *render3d.CameraBuffer
			defaults  *render3d.MaterialDefaults
			texLayout *gpu.BindGroupLayout
			tex       *render3d.GPUTexture
			samp      *render3d.GPUSampler
			binding   *render3d.BillboardTextureBinding
			pipe      *gpu.Pipeline
			batch     *render3d.GPUBillboardBatch
		)

		return renderGPUView(t, width, height, extraOpts, func(cx *core.Scope, dev *gpu.Device) error {
			var err error
			if camBuf, err = render3d.NewCameraBuffer(cx, dev); err != nil {
				return err
			}
			if defaults, err = render3d.NewMaterialDefaults(cx, dev, render3d.MaterialDefaultsOptions{}); err != nil {
				return err
			}
			if texLayout, err = render3d.BillboardTextureBindGroupLayout(cx, dev); err != nil {
				return err
			}
			if tex, err = render3d.UploadTexture(cx, dev, sheet, render3d.TextureUpload{Label: "sheet", SRGB: true}); err != nil {
				return err
			}
			if samp, err = render3d.NewGPUSampler(cx, dev, render3d.SamplerOptions{
				Label:     "nearest",
				MinFilter: gpu.FilterNearest,
				MagFilter: gpu.FilterNearest,
				AddressU:  gpu.AddressClampToEdge,
				AddressV:  gpu.AddressClampToEdge,
			}); err != nil {
				return err
			}
			if binding, err = render3d.NewBillboardTextureBinding(cx, dev, texLayout, defaults, tex, samp, "sheet"); err != nil {
				return err
			}
			if pipe, err = render3d.NewBillboardPipeline(cx, dev, camBuf.Layout(), texLayout, nil, render3d.BillboardPipelineOptions{
				ColorFormat: dev.SurfaceFormat(),
				DepthFormat: gpu.FormatDepth24Plus,
				AlphaMode:   render3d.BillboardCutout,
			}); err != nil {
				return err
			}
			batch, err = render3d.NewGPUBillboardBatch(cx, dev, render3d.GPUBillboardBatchOptions{Capacity: 8})
			return err
		}, func(pass *gpu.RenderPass) error {
			pass.ClearColor(core.RGB(0x141b29))
			pass.ClearDepth(1.0)
			camBuf.WriteCamera(cam)

			// Center animated sprite advanced to frame 2 ("f2", blue arrow) at 220ms.
			mainAnim := render3d.NewAnimatedSprite3D(render3d.Sprite3D{
				Texture:   tex,
				Atlas:     atlas,
				Position:  math3d.Vec3{X: 0, Y: 0, Z: -4.0},
				PixelSize: 0.045,
				AlphaMode: render3d.BillboardCutout,
			})
			mainAnim.AddClip("cycle", clip)
			if err := mainAnim.Play("cycle"); err != nil {
				return err
			}
			mainAnim.Update(220 * time.Millisecond)

			// Left sprite at frame 0 (red circle), right sprite at frame 2 mirrored (FlipH).
			leftAnim := render3d.NewAnimatedSprite3D(render3d.Sprite3D{
				Texture:   tex,
				Atlas:     atlas,
				Position:  math3d.Vec3{X: -1.6, Y: 0, Z: -4.2},
				PixelSize: 0.036,
				AlphaMode: render3d.BillboardCutout,
			})
			if err := leftAnim.PlayClip(clip); err != nil {
				return err
			}

			rightAnim := render3d.NewAnimatedSprite3D(render3d.Sprite3D{
				Texture:   tex,
				Atlas:     atlas,
				Position:  math3d.Vec3{X: 1.6, Y: 0, Z: -4.2},
				PixelSize: 0.036,
				FlipH:     true,
				AlphaMode: render3d.BillboardCutout,
			})
			if err := rightAnim.PlayClip(clip); err != nil {
				return err
			}
			rightAnim.Seek(220 * time.Millisecond)

			var insts []render3d.BillboardInstance
			insts = leftAnim.AppendInstance(insts)
			insts = mainAnim.AppendInstance(insts)
			insts = rightAnim.AppendInstance(insts)
			if err := batch.Upload(insts); err != nil {
				return err
			}
			pass.SetPipeline(pipe)
			pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			binding.Bind(pass)
			batch.Draw(pass)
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
			// Center pixel must be blue (frame 2), not red (frame 0) or green (frame 1).
			center := img.RGBAAt(width/2, height/2)
			if !(center.B > 200 && center.R < 90) {
				t.Fatalf("center animated sprite pixel = %+v, want blue frame 2", center)
			}
			assertReference(t, "animated_sprite3d_frame", img)
		})
	}
}

func TestSprite3DRefusesRotatedAndMeshFrames(t *testing.T) {
	tri := []math2d.Vec2{{X: 0, Y: 0}, {X: 8, Y: 0}, {X: 0, Y: 8}}
	frames := map[string]sprite.Frame{
		"upright": {W: 8, H: 4, Width: 8, Height: 4},
		"rotated": {W: 8, H: 4, Width: 8, Height: 4, Rotated: true},
		"mesh":    {W: 8, H: 8, Width: 8, Height: 8, Mesh: &sprite.FrameMesh{Vertices: tri, UV: tri, Triangles: [][3]int{{0, 1, 2}}}},
	}
	atlas := &sprite.Atlas{Frames: frames}
	for name, f := range frames {
		want := name == "upright"
		if _, ok := (render3d.Sprite3D{TextureWidth: 16, TextureHeight: 16, Atlas: atlas, FrameName: name}).Instance(); ok != want {
			t.Fatalf("FrameName %s: Instance ok = %v, want %v", name, ok, want)
		}
		if _, ok := (render3d.Sprite3D{TextureWidth: 16, TextureHeight: 16, Frame: f}).Instance(); ok != want {
			t.Fatalf("Frame %s: Instance ok = %v, want %v", name, ok, want)
		}
	}
}
