package render3d_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func uploadRGBA16FloatTex(t *testing.T, dev *gpu.Device, w, h uint32, fn func(x, y int) [4]float32) *gpu.Texture {
	t.Helper()
	tex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label:     "test.hdr",
		Dimension: gpu.Dim2D,
		Width:     w,
		Height:    h,
		MipLevels: 1,
		Format:    gpu.FormatRGBA16Float,
		Usage:     gpu.TextureSampled | gpu.TextureCopyDst | gpu.TextureRenderAttachment,
	})
	if err != nil {
		t.Fatalf("CreateTexture RGBA16Float: %v", err)
	}
	buf := make([]byte, int(w*h)*8)
	for y := range int(h) {
		for x := range int(w) {
			c := fn(x, y)
			off := (y*int(w) + x) * 8
			binary.LittleEndian.PutUint16(buf[off+0:], float32ToHalf(c[0]))
			binary.LittleEndian.PutUint16(buf[off+2:], float32ToHalf(c[1]))
			binary.LittleEndian.PutUint16(buf[off+4:], float32ToHalf(c[2]))
			binary.LittleEndian.PutUint16(buf[off+6:], float32ToHalf(c[3]))
		}
	}
	dev.WriteTextureMip(tex, 0, 0, buf, w*8)
	return tex
}

func uploadRGBA8Tex(t *testing.T, dev *gpu.Device, label string, w, h uint32, fn func(x, y int) [4]byte) *gpu.Texture {
	t.Helper()
	tex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label:     label,
		Dimension: gpu.Dim2D,
		Width:     w,
		Height:    h,
		MipLevels: 1,
		Format:    gpu.FormatRGBA8Unorm,
		Usage:     gpu.TextureSampled | gpu.TextureCopyDst | gpu.TextureRenderAttachment,
	})
	if err != nil {
		t.Fatalf("CreateTexture %s: %v", label, err)
	}
	buf := make([]byte, int(w*h)*4)
	for y := range int(h) {
		for x := range int(w) {
			c := fn(x, y)
			off := (y*int(w) + x) * 4
			buf[off+0] = c[0]
			buf[off+1] = c[1]
			buf[off+2] = c[2]
			buf[off+3] = c[3]
		}
	}
	dev.WriteTextureMip(tex, 0, 0, buf, w*4)
	return tex
}

func float32ToHalf(f float32) uint16 {
	bits := math.Float32bits(f)
	sign := uint16((bits >> 16) & 0x8000)
	exp := int((bits>>23)&0xff) - 127 + 15
	mant := bits & 0x007fffff
	if exp <= 0 {
		if exp < -10 {
			return sign
		}
		mant |= 0x00800000
		shift := uint(14 - exp)
		return sign | uint16(mant>>shift)
	}
	if exp >= 31 {
		return sign | 0x7c00
	}
	return sign | uint16(exp<<10) | uint16(mant>>13)
}

func readbackRGBA8(t *testing.T, dev *gpu.Device, tex *gpu.Texture) *image.RGBA {
	t.Helper()
	d := tex.Desc()
	var (
		img     *image.RGBA
		readErr error
		done    bool
	)
	dev.ReadTexture(tex, gpu.TextureRegion{Width: d.Width, Height: d.Height}, func(b []byte, err error) {
		readErr = err
		done = true
		if err == nil {
			img = image.NewRGBA(image.Rect(0, 0, int(d.Width), int(d.Height)))
			copy(img.Pix, b)
		}
	})
	if !done {
		t.Fatal("ReadTexture did not complete synchronously on software device")
	}
	if readErr != nil {
		t.Fatalf("ReadTexture: %v", readErr)
	}
	return img
}

// ============================================================================
// 1. Progressive Mip-Chain Bloom, Karis Average & Selective Bloom Mask
// ============================================================================

func TestBloomPyramidSmoothWideHalo(t *testing.T) {
	const w, h = 128, 128
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	// Small 6x6 bright HDR emitter at center against black background.
	srcTex := uploadRGBA16FloatTex(t, dev, w, h, func(x, y int) [4]float32 {
		if x >= 61 && x < 67 && y >= 61 && y < 67 {
			return [4]float32{6.0, 4.0, 2.0, 1.0}
		}
		return [4]float32{0.0, 0.0, 0.0, 1.0}
	})
	defer func() { _ = srcTex.Close() }()

	cfg := render3d.DefaultPyramidBloomConfig()
	cfg.Threshold = 1.0
	cfg.SoftKnee = 0.25
	cfg.Intensity = 1.5
	cfg.MipLevels = 5
	cfg.FilterRadius = 1.0
	cfg.KarisAverage = false

	pyr, err := render3d.NewBloomPass(nil, dev, render3d.BloomPassOptions{
		Width:        w,
		Height:       h,
		ColorFormat:  gpu.FormatRGBA16Float,
		OutputFormat: gpu.FormatRGBA8Unorm,
		Config:       cfg,
	})
	if err != nil {
		t.Fatalf("NewBloomPass(pyramid): %v", err)
	}
	defer func() { _ = pyr.Close() }()

	if pyr.MipLevelCount() != 5 {
		t.Fatalf("MipLevelCount() = %d, want 5", pyr.MipLevelCount())
	}

	enc := dev.BeginEncoder()
	if err := pyr.Apply(dev, enc, srcTex, nil); err != nil {
		t.Fatalf("BloomPass.Apply(pyramid): %v", err)
	}
	dev.Submit(enc.Finish())
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	pyrImg := sr.Image()

	// Measure average brightness in concentric rings around (64, 64).
	ringMean := func(img *image.RGBA, rMin, rMax float64) float64 {
		var sum float64
		var n int
		for y := range h {
			for x := range w {
				dx := float64(x) - 63.5
				dy := float64(y) - 63.5
				r := math.Hypot(dx, dy)
				if r >= rMin && r < rMax {
					sum += float64(post3dLuma(img, x, y))
					n++
				}
			}
		}
		if n == 0 {
			return 0
		}
		return sum / float64(n)
	}

	r1 := ringMean(pyrImg, 5, 10)
	r2 := ringMean(pyrImg, 10, 18)
	r3 := ringMean(pyrImg, 18, 28)
	r4 := ringMean(pyrImg, 28, 42)
	if !(r1 > r2 && r2 > r3 && r3 > r4 && r4 > 0.005) {
		t.Errorf("expected smooth monotonic wide halo across 5 mips, got rings r1=%.4f r2=%.4f r3=%.4f r4=%.4f", r1, r2, r3, r4)
	}

	// Compare wide halo reach against single-resolution Gaussian bloom.
	gaussCfg := render3d.DefaultBloomConfig()
	gaussCfg.Threshold = cfg.Threshold
	gaussCfg.SoftKnee = cfg.SoftKnee
	gaussCfg.Intensity = cfg.Intensity
	gaussCfg.Radius = 1.5
	gaussCfg.BlurPasses = 2
	gauss, err := render3d.NewBloomPass(nil, dev, render3d.BloomPassOptions{
		Width:        w,
		Height:       h,
		ColorFormat:  gpu.FormatRGBA16Float,
		OutputFormat: gpu.FormatRGBA8Unorm,
		Config:       gaussCfg,
	})
	if err != nil {
		t.Fatalf("NewBloomPass(gaussian): %v", err)
	}
	defer func() { _ = gauss.Close() }()

	enc2 := dev.BeginEncoder()
	if err := gauss.Apply(dev, enc2, srcTex, nil); err != nil {
		t.Fatalf("BloomPass.Apply(gaussian): %v", err)
	}
	dev.Submit(enc2.Finish())
	gaussImg := sr.Image()
	gaussFar := ringMean(gaussImg, 20, 36)
	pyrFar := ringMean(pyrImg, 20, 36)
	if pyrFar <= gaussFar*2.0 {
		t.Errorf("pyramid wide halo (%.4f) did not exceed Gaussian far ring (%.4f) by 2x", pyrFar, gaussFar)
	}
}

func TestBloomPyramidKarisFireflySuppression(t *testing.T) {
	const w, h = 64, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	// Left side: single extreme HDR specular firefly pixel (60.0) at (16, 32).
	// Right side: uniform 12x12 bright patch (2.2) centered at (48, 32).
	srcTex := uploadRGBA16FloatTex(t, dev, w, h, func(x, y int) [4]float32 {
		if x == 16 && y == 32 {
			return [4]float32{60.0, 60.0, 60.0, 1.0}
		}
		if x >= 42 && x < 54 && y >= 26 && y < 38 {
			return [4]float32{2.2, 2.2, 2.2, 1.0}
		}
		return [4]float32{0.0, 0.0, 0.0, 1.0}
	})
	defer func() { _ = srcTex.Close() }()

	render := func(karis bool) *image.RGBA {
		cfg := render3d.DefaultPyramidBloomConfig()
		cfg.Threshold = 1.0
		cfg.SoftKnee = 0.2
		cfg.Intensity = 0.25
		cfg.MipLevels = 4
		cfg.KarisAverage = karis
		p, err := render3d.NewBloomPass(nil, dev, render3d.BloomPassOptions{
			Width:        w,
			Height:       h,
			ColorFormat:  gpu.FormatRGBA16Float,
			OutputFormat: gpu.FormatRGBA8Unorm,
			Config:       cfg,
		})
		if err != nil {
			t.Fatalf("NewBloomPass(karis=%v): %v", karis, err)
		}
		defer func() { _ = p.Close() }()
		enc := dev.BeginEncoder()
		if err := p.Apply(dev, enc, srcTex, nil); err != nil {
			t.Fatalf("Apply(karis=%v): %v", karis, err)
		}
		dev.Submit(enc.Finish())
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		return sr.Image()
	}

	noKaris := render(false)
	withKaris := render(true)

	// Measure halo energy around the single firefly pixel (excluding the center pixel itself).
	fireflyHalo := func(img *image.RGBA) float64 {
		var sum float64
		for y := 24; y <= 40; y++ {
			for x := 8; x <= 24; x++ {
				if x == 16 && y == 32 {
					continue
				}
				sum += float64(post3dLuma(img, x, y))
			}
		}
		return sum
	}
	patchHalo := func(img *image.RGBA) float64 {
		var sum float64
		for y := 20; y <= 44; y++ {
			for x := 36; x <= 60; x++ {
				if x >= 42 && x < 54 && y >= 26 && y < 38 {
					continue
				}
				sum += float64(post3dLuma(img, x, y))
			}
		}
		return sum
	}

	ffNo := fireflyHalo(noKaris)
	ffYes := fireflyHalo(withKaris)
	if ffNo <= 1.0 {
		t.Fatalf("expected strong firefly halo without Karis, got %.3f", ffNo)
	}
	if ffYes >= ffNo*0.45 {
		t.Errorf("KarisAverage did not sufficiently suppress firefly halo: withKaris=%.3f vs noKaris=%.3f", ffYes, ffNo)
	}

	pNo := patchHalo(noKaris)
	pYes := patchHalo(withKaris)
	if pYes < pNo*0.6 {
		t.Errorf("KarisAverage unexpectedly dimmed uniform patch halo: withKaris=%.3f vs noKaris=%.3f", pYes, pNo)
	}
}

func TestBloomSelectiveMaskIsolation(t *testing.T) {
	const w, h = 64, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	// Two identical bright HDR squares: left at x=[12..20], right at x=[44..52].
	srcTex := uploadRGBA16FloatTex(t, dev, w, h, func(x, y int) [4]float32 {
		if y >= 28 && y < 36 && ((x >= 12 && x < 20) || (x >= 44 && x < 52)) {
			return [4]float32{4.0, 3.0, 1.5, 1.0}
		}
		return [4]float32{0.0, 0.0, 0.0, 1.0}
	})
	defer func() { _ = srcTex.Close() }()

	// Selective mask: white on left half (x < 32), black on right half (x >= 32).
	maskTex := uploadRGBA8Tex(t, dev, "bloom.mask", w, h, func(x, y int) [4]byte {
		if x < 32 {
			return [4]byte{255, 255, 255, 255}
		}
		return [4]byte{0, 0, 0, 255}
	})
	defer func() { _ = maskTex.Close() }()

	for _, mode := range []render3d.BloomMode{render3d.BloomModePyramid, render3d.BloomModeGaussian} {
		t.Run(mode.String(), func(t *testing.T) {
			cfg := render3d.DefaultPyramidBloomConfig()
			cfg.Mode = mode
			cfg.Threshold = 1.0
			cfg.Intensity = 1.2
			cfg.MipLevels = 4
			p, err := render3d.NewBloomPass(nil, dev, render3d.BloomPassOptions{
				Width:        w,
				Height:       h,
				ColorFormat:  gpu.FormatRGBA16Float,
				OutputFormat: gpu.FormatRGBA8Unorm,
				Config:       cfg,
			})
			if err != nil {
				t.Fatalf("NewBloomPass: %v", err)
			}
			defer func() { _ = p.Close() }()

			enc := dev.BeginEncoder()
			if err := p.ApplyWithMask(dev, enc, srcTex, maskTex, nil); err != nil {
				t.Fatalf("ApplyWithMask: %v", err)
			}
			dev.Submit(enc.Finish())
			if err := sr.LastError(); err != nil {
				t.Fatalf("software renderer: %v", err)
			}
			img := sr.Image()

			var leftHalo, rightHalo int
			for y := 20; y < 44; y++ {
				for x := 4; x < 28; x++ {
					if y >= 28 && y < 36 && x >= 12 && x < 20 {
						continue
					}
					if post3dLuma(img, x, y) > 0.04 {
						leftHalo++
					}
				}
				for x := 36; x < 60; x++ {
					if y >= 28 && y < 36 && x >= 44 && x < 52 {
						continue
					}
					if post3dLuma(img, x, y) > 0.04 {
						rightHalo++
					}
				}
			}
			if leftHalo < 40 {
				t.Errorf("%s: masked-in left box produced only %d halo pixels, want >= 40", mode, leftHalo)
			}
			if rightHalo > 0 {
				t.Errorf("%s: masked-out right box leaked %d halo pixels, want 0", mode, rightHalo)
			}

			// Also verify SetMaskTexture / MaskTexture round-trip.
			if err := p.SetMaskTexture(maskTex); err != nil {
				t.Fatalf("SetMaskTexture: %v", err)
			}
			if p.MaskTexture() != maskTex {
				t.Fatal("MaskTexture() mismatch")
			}
		})
	}
}

func TestBloomPyramidLifecycleScopeAndLeaks(t *testing.T) {
	before := render3d.ResourceSummary()

	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	root := testNewRootScope(t)
	owner := testChildScope(root)
	transient := testChildScope(root)

	var bloom *render3d.BloomPass
	var err error
	// Create inside a transient scope while passing owner as cx (owner-capture check).
	transient.Run(func() {
		bloom, err = render3d.NewBloomPass(owner, dev, render3d.BloomPassOptions{
			Width:        32,
			Height:       32,
			ColorFormat:  gpu.FormatRGBA16Float,
			OutputFormat: gpu.FormatRGBA8Unorm,
			Config:       render3d.DefaultPyramidBloomConfig(),
		})
	})
	if err != nil {
		t.Fatalf("NewBloomPass: %v", err)
	}
	transient.Dispose()
	if !bloom.Valid() {
		t.Fatal("BloomPass lost validity when transient scope was disposed")
	}

	// Same-encoder ring growth + Resize + BeginFrame.
	srcTex := uploadRGBA16FloatTex(t, dev, 32, 32, func(x, y int) [4]float32 {
		return [4]float32{2.0, 2.0, 2.0, 1.0}
	})
	defer func() { _ = srcTex.Close() }()

	dstA := uploadRGBA8Tex(t, dev, "dstA", 32, 32, func(x, y int) [4]byte { return [4]byte{} })
	defer func() { _ = dstA.Close() }()
	dstB := uploadRGBA8Tex(t, dev, "dstB", 32, 32, func(x, y int) [4]byte { return [4]byte{} })
	defer func() { _ = dstB.Close() }()

	bloom.BeginFrame()
	enc := dev.BeginEncoder()
	// Run 5 pyramid passes in one encoder (~45 ring slots > initial cap 32) to trigger mid-encoder ring growth.
	// Pass 0 writes low intensity into dstA; passes 1..4 write higher intensity into dstB.
	for i := range 5 {
		cfg := bloom.Config()
		cfg.Intensity = 0.2 * float32(i+1)
		if err := bloom.SetConfig(cfg); err != nil {
			t.Fatalf("SetConfig: %v", err)
		}
		dst := dstB
		if i == 0 {
			dst = dstA
		}
		if err := bloom.Apply(dev, enc, srcTex, dst); err != nil {
			t.Fatalf("Apply #%d: %v", i, err)
		}
	}
	dev.Submit(enc.Finish())
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}

	if err := bloom.Resize(dev, 48, 48); err != nil {
		t.Fatalf("Resize: %v", err)
	}
	bloom.BeginFrame()
	if err := bloom.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	owner.Dispose()

	// Verify disposed scope rejected cleanly with zero leaks.
	if _, err := render3d.NewBloomPass(owner, dev, render3d.BloomPassOptions{Width: 16, Height: 16}); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Errorf("NewBloomPass(disposed scope) = %v, want ErrInvalidPostProcess", err)
	}

	after := render3d.ResourceSummary()
	if after != before {
		t.Errorf("BloomPass leaked GPU resources: before=%+v after=%+v", before, after)
	}
}

// ============================================================================
// 2. SSAO Half-Res Bilateral Upsampling + Normal-Aware GTAO
// ============================================================================

// renderStepWallScene renders a bright flat background wall (z = -6) with a foreground
// occluding box + floor corner (z = -2.0) in the left half so a sharp depth step
// separates dark foreground AO from the unoccluded bright background wall.
func renderStepWallScene(t *testing.T, dev *gpu.Device, w, h uint32, cam *scene3d.Camera, reversedZ bool) (*gpu.RenderTarget, *gpu.Texture) {
	t.Helper()
	sceneRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label:       "step.scene",
		Width:       w,
		Height:      h,
		ColorFormat: gpu.FormatRGBA16Float,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget: %v", err)
	}
	sp := newPost3dScenePipeline(t, nil, dev, gpu.FormatRGBA16Float, gpu.FormatDepth32Float)
	defer func() { _ = sp.cam.Close() }()

	if reversedZ {
		// Override pipeline depth compare to GreaterEqual for reversed-Z.
		mod, err := gpu.CompileShader(gpu.ShaderDesc{Label: "revz.scene", Source: post3dSceneWGSL})
		if err != nil {
			t.Fatalf("CompileShader: %v", err)
		}
		pipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
			Label:    "revz.scene.pipe",
			Vertex:   gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
			Fragment: gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
			Layouts:  []*gpu.BindGroupLayout{sp.cam.Layout()},
			VertexBuffers: []gpu.VertexBufferLayout{{
				Stride: 10 * 4,
				Attributes: []gpu.VertexAttribute{
					{Location: 0, Offset: 0, Format: gpu.VertexFloat32x3},
					{Location: 1, Offset: 3 * 4, Format: gpu.VertexFloat32x3},
					{Location: 2, Offset: 6 * 4, Format: gpu.VertexFloat32x4},
				},
			}},
			Primitive: gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
			Targets:   []gpu.ColorTargetState{{Format: gpu.FormatRGBA16Float, WriteMask: gpu.ColorWriteAll}},
			DepthStencil: &gpu.DepthStencilState{
				Format:       gpu.FormatDepth32Float,
				DepthWrite:   true,
				DepthCompare: gpu.CompareGreaterEqual,
			},
		})
		if err != nil {
			t.Fatalf("CreatePipeline revZ: %v", err)
		}
		defer func() { _ = pipe.Close() }()
		sp.pipe = pipe
	}

	bright := [3]float32{0.85, 0.85, 0.85}
	var verts []float32
	// Full background wall at Z = -6.0
	verts = post3dAppendQuad(verts,
		math3d.Vec3{X: -8, Y: -6, Z: -6.0},
		math3d.Vec3{X: 8, Y: -6, Z: -6.0},
		math3d.Vec3{X: 8, Y: 6, Z: -6.0},
		math3d.Vec3{X: -8, Y: 6, Z: -6.0},
		math3d.Vec3{Z: 1}, bright, 1.0)
	// Foreground concave L-corner on left side at Z = -2.2 (heavy AO right up to its right silhouette edge!)
	verts = post3dAppendQuad(verts,
		math3d.Vec3{X: -3.0, Y: -0.6, Z: -2.2},
		math3d.Vec3{X: -0.05, Y: -0.6, Z: -2.2},
		math3d.Vec3{X: -0.05, Y: 0.6, Z: -2.2},
		math3d.Vec3{X: -3.0, Y: 0.6, Z: -2.2},
		math3d.Vec3{Z: 1}, bright, 1.0)
	// Perpendicular occluder wall jutting out toward camera right next to x = -0.05 so the foreground edge has dark AO.
	verts = post3dAppendQuad(verts,
		math3d.Vec3{X: -0.15, Y: -0.6, Z: -2.2},
		math3d.Vec3{X: -0.15, Y: -0.6, Z: -1.4},
		math3d.Vec3{X: -0.15, Y: 0.6, Z: -1.4},
		math3d.Vec3{X: -0.15, Y: 0.6, Z: -2.2},
		math3d.Vec3{X: 1}, bright, 1.0)

	vb, err := dev.CreateBuffer(nil, gpu.BufferDesc{Label: "step.vb", Usage: gpu.UsageVertex, Data: post3dPackFloats(verts)})
	if err != nil {
		t.Fatalf("CreateBuffer: %v", err)
	}
	defer func() { _ = vb.Close() }()

	sp.cam.WriteCamera(cam)
	clearDepth := float32(1.0)
	if reversedZ {
		clearDepth = 0.0
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			Texture:    sceneRT.Color,
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x202020),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			Texture:      sceneRT.Depth,
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   clearDepth,
		},
	})
	sp.draw(pass, vb, uint32(len(verts)/10))
	pass.End()
	dev.Submit(enc.Finish())

	// Also build a flat +Z view-space normal texture matching the front-facing walls.
	normTex := uploadRGBA8Tex(t, dev, "step.normals", w, h, func(x, y int) [4]byte {
		return [4]byte{128, 128, 255, 255}
	})
	return sceneRT, normTex
}

func TestSSAOHalfResBilateralEliminatesDepthEdgeHalo(t *testing.T) {
	const w, h = 96, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 0}, math3d.DegToRad(50), float32(w)/float32(h), 0.2, 30.0)
	cam.LookAt(math3d.Vec3{Z: -4}, math3d.Vec3Up())

	sceneRT, normTex := renderStepWallScene(t, dev, w, h, cam, false)
	defer func() { _ = sceneRT.Close() }()
	defer func() { _ = normTex.Close() }()

	cfg := render3d.SSAOConfigFromCamera(cam)
	cfg.Radius = 0.75
	cfg.Bias = 0.02
	cfg.Intensity = 2.5
	cfg.Power = 1.5
	cfg.SampleCount = 12
	cfg.BlurRadius = 1
	cfg.DepthThreshold = 0.25
	cfg.HalfRes = true

	ssao, err := render3d.NewSSAOPass(nil, dev, render3d.SSAOPassOptions{
		Width:        w,
		Height:       h,
		ColorFormat:  gpu.FormatRGBA16Float,
		OutputFormat: gpu.FormatRGBA8Unorm,
		Config:       cfg,
	})
	if err != nil {
		t.Fatalf("NewSSAOPass(HalfRes): %v", err)
	}
	defer func() { _ = ssao.Close() }()

	enc := dev.BeginEncoder()
	if err := ssao.Apply(dev, enc, sceneRT.Color, sceneRT.Depth, nil); err != nil {
		t.Fatalf("SSAOPass.Apply(HalfRes): %v", err)
	}
	dev.Submit(enc.Finish())
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	img := sr.Image()

	// Background wall immediately to the right of the foreground silhouette (x = w/2 .. w/2+3, y = h/2)
	// must NOT suffer dark AO bleeding from the foreground crease; compare against far-right open wall.
	openWall := post3dRegionLumaMean(img, w-16, h/2-4, w-6, h/2+4)
	edgeWall := post3dRegionLumaMean(img, w/2+1, h/2-4, w/2+4, h/2+4)
	if edgeWall < openWall-0.03 {
		t.Errorf("HalfRes SSAO bilateral upsampling bled dark halo onto background wall: edge=%.4f vs open=%.4f", edgeWall, openWall)
	}
}

func TestGTAONormalAwareRemovesDepthDerivativeFaceting(t *testing.T) {
	const w, h = 64, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	// Render a staircase of depth micro-steps (simulating coarse quantized depth or faceted silhouette)
	// while supplying a smooth uniform view-space normal (+Z) in normalTex.
	// Without normalTex, depth finite differences fluctuate across the micro-steps causing visible AO noise/faceting;
	// WITH normalTex, GTAO uses the exact smooth surface normal and produces uniform smooth AO.
	sceneRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label:       "gtao.facet.scene",
		Width:       w,
		Height:      h,
		ColorFormat: gpu.FormatRGBA16Float,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget: %v", err)
	}
	defer func() { _ = sceneRT.Close() }()

	sp := newPost3dScenePipeline(t, nil, dev, gpu.FormatRGBA16Float, gpu.FormatDepth32Float)
	defer func() { _ = sp.cam.Close() }()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 4.0}, math3d.DegToRad(45), 1.0, 0.2, 20.0)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())

	// Build a sawtooth/corrugated tilted sheet of thin alternating-angle strips (strong depth-derivative faceting).
	gray := [3]float32{0.8, 0.8, 0.8}
	var verts []float32
	for i := range 16 {
		x0 := -2.0 + float32(i)*0.25
		x1 := x0 + 0.125
		x2 := x0 + 0.25
		verts = post3dAppendQuad(verts,
			math3d.Vec3{X: x0, Y: -2, Z: 0.0},
			math3d.Vec3{X: x1, Y: -2, Z: 0.14},
			math3d.Vec3{X: x1, Y: 2, Z: 0.14},
			math3d.Vec3{X: x0, Y: 2, Z: 0.0},
			math3d.Vec3{Z: 1}, gray, 1.0)
		verts = post3dAppendQuad(verts,
			math3d.Vec3{X: x1, Y: -2, Z: 0.14},
			math3d.Vec3{X: x2, Y: -2, Z: 0.0},
			math3d.Vec3{X: x2, Y: 2, Z: 0.0},
			math3d.Vec3{X: x1, Y: 2, Z: 0.14},
			math3d.Vec3{Z: 1}, gray, 1.0)
	}
	vb, err := dev.CreateBuffer(nil, gpu.BufferDesc{Label: "gtao.facet.vb", Usage: gpu.UsageVertex, Data: post3dPackFloats(verts)})
	if err != nil {
		t.Fatalf("CreateBuffer: %v", err)
	}
	defer func() { _ = vb.Close() }()

	sp.cam.WriteCamera(cam)
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			Texture:    sceneRT.Color,
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x101010),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			Texture:      sceneRT.Depth,
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   1.0,
		},
	})
	sp.draw(pass, vb, uint32(len(verts)/10))
	pass.End()
	dev.Submit(enc.Finish())

	// Smooth uniform view-space normal (+Z = (0, 0, 1) encoded as (128, 128, 255)).
	smoothNorm := uploadRGBA8Tex(t, dev, "gtao.smooth.norm", w, h, func(x, y int) [4]byte {
		return [4]byte{128, 128, 255, 255}
	})
	defer func() { _ = smoothNorm.Close() }()

	cfg := render3d.GTAOConfigFromCamera(cam)
	cfg.Radius = 0.5
	cfg.Intensity = 1.6
	cfg.BlurRadius = 0 // Inspect raw GTAO output directly without spatial blur masking differences.
	cfg.SliceCount = 4
	cfg.StepsPerSlice = 4

	gtao, err := render3d.NewGTAOPass(nil, dev, render3d.GTAOPassOptions{
		Width:        w,
		Height:       h,
		ColorFormat:  gpu.FormatRGBA16Float,
		OutputFormat: gpu.FormatRGBA8Unorm,
		Config:       cfg,
	})
	if err != nil {
		t.Fatalf("NewGTAOPass: %v", err)
	}
	defer func() { _ = gtao.Close() }()

	runWithNormals := func(norm *gpu.Texture) *image.RGBA {
		gtao.BeginFrame()
		e := dev.BeginEncoder()
		if err := gtao.Apply(dev, e, sceneRT.Color, sceneRT.Depth, norm, nil); err != nil {
			t.Fatalf("GTAOPass.Apply(norm=%v): %v", norm != nil, err)
		}
		dev.Submit(e.Finish())
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		return sr.Image()
	}

	depthOnlyImg := runWithNormals(nil)
	normalAwareImg := runWithNormals(smoothNorm)

	// Measure horizontal row-to-pixel high-frequency variance (faceting) in the interior.
	rowGradMean := func(img *image.RGBA) float64 {
		var sum float64
		var n int
		for y := 16; y < 48; y++ {
			for x := 16; x < 47; x++ {
				sum += math.Abs(float64(post3dLuma(img, x+1, y)) - float64(post3dLuma(img, x, y)))
				n++
			}
		}
		return sum / float64(n)
	}

	depthGrad := rowGradMean(depthOnlyImg)
	normGrad := rowGradMean(normalAwareImg)
	if normGrad >= depthGrad {
		t.Errorf("normal-aware GTAO did not reduce depth-derivative faceting: normalGrad=%.4f >= depthGrad=%.4f", normGrad, depthGrad)
	}
}

func TestGTAOCreaseMultiBounceHalfResAndDepthModes(t *testing.T) {
	const w, h = 96, 64

	for _, tc := range []struct {
		name      string
		reversedZ bool
		infFar    bool
		halfRes   bool
	}{
		{"standardZ_full", false, false, false},
		{"standardZ_halfRes", false, false, true},
		{"reversedZ_finite", true, false, true},
		{"reversedZ_infinite", true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
			defer sr.Close()
			dev := sr.Device()

			var proj math3d.Mat4
			aspect := float32(w) / float32(h)
			fov := math3d.DegToRad(48)
			if tc.reversedZ {
				if tc.infFar {
					proj = math3d.PerspectiveReversedZO(fov, aspect, 0.2, float32(math.Inf(1)))
				} else {
					proj = math3d.PerspectiveReversedZO(fov, aspect, 0.2, 30.0)
				}
			} else {
				proj = math3d.Perspective(fov, aspect, 0.2, 30.0)
			}

			cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 2.2, Y: 2.4, Z: 3.6}, fov, aspect, 0.2, 30.0)
			cam.LookAt(math3d.Vec3{X: 0, Y: 0.4, Z: -0.3}, math3d.Vec3Up())

			sceneRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
				Label:       "gtao.scene",
				Width:       w,
				Height:      h,
				ColorFormat: gpu.FormatRGBA16Float,
				DepthFormat: gpu.FormatDepth32Float,
			})
			if err != nil {
				t.Fatalf("CreateRenderTarget: %v", err)
			}
			defer func() { _ = sceneRT.Close() }()

			// Render saturated reddish floor + cube resting on floor so we can test BOTH crease darkening AND MultiBounce!
			reddish := [3]float32{0.9, 0.2, 0.15}
			var verts []float32
			verts = post3dAppendQuad(verts,
				math3d.Vec3{X: -6, Y: 0, Z: 6},
				math3d.Vec3{X: 6, Y: 0, Z: 6},
				math3d.Vec3{X: 6, Y: 0, Z: -3},
				math3d.Vec3{X: -6, Y: 0, Z: -3},
				math3d.Vec3Up(), reddish, 1.0)
			verts = post3dAppendBox(verts, math3d.Vec3{X: 0, Y: 0.6, Z: 0.0}, math3d.Vec3{X: 0.65, Y: 0.6, Z: 0.65}, reddish, 1.0)
			vb, err := dev.CreateBuffer(nil, gpu.BufferDesc{Label: "gtao.vb", Usage: gpu.UsageVertex, Data: post3dPackFloats(verts)})
			if err != nil {
				t.Fatalf("CreateBuffer: %v", err)
			}
			defer func() { _ = vb.Close() }()

			camBuf, err := render3d.NewCameraBuffer(nil, dev)
			if err != nil {
				t.Fatalf("NewCameraBuffer: %v", err)
			}
			defer func() { _ = camBuf.Close() }()
			view := cam.ViewMatrix()
			camBuf.Write(render3d.CameraUniform{
				View:     view,
				Proj:     proj,
				ViewProj: proj.Mul(view),
				Eye:      cam.Eye(),
			})

			mod, err := gpu.CompileShader(gpu.ShaderDesc{Label: "gtao.scene.sh", Source: post3dSceneWGSL})
			if err != nil {
				t.Fatalf("CompileShader: %v", err)
			}
			cmp := gpu.CompareLessEqual
			clearD := float32(1.0)
			if tc.reversedZ {
				cmp = gpu.CompareGreaterEqual
				clearD = 0.0
			}
			pipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
				Label:    "gtao.scene.pipe",
				Vertex:   gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
				Fragment: gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
				Layouts:  []*gpu.BindGroupLayout{camBuf.Layout()},
				VertexBuffers: []gpu.VertexBufferLayout{{
					Stride: 10 * 4,
					Attributes: []gpu.VertexAttribute{
						{Location: 0, Offset: 0, Format: gpu.VertexFloat32x3},
						{Location: 1, Offset: 3 * 4, Format: gpu.VertexFloat32x3},
						{Location: 2, Offset: 6 * 4, Format: gpu.VertexFloat32x4},
					},
				}},
				Primitive: gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
				Targets:   []gpu.ColorTargetState{{Format: gpu.FormatRGBA16Float, WriteMask: gpu.ColorWriteAll}},
				DepthStencil: &gpu.DepthStencilState{
					Format:       gpu.FormatDepth32Float,
					DepthWrite:   true,
					DepthCompare: cmp,
				},
			})
			if err != nil {
				t.Fatalf("CreatePipeline: %v", err)
			}
			defer func() { _ = pipe.Close() }()

			encScene := dev.BeginEncoder()
			p := encScene.BeginRenderPass(gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{
					Texture:    sceneRT.Color,
					LoadOp:     gpu.LoadClear,
					StoreOp:    gpu.StoreStore,
					ClearColor: core.RGB(0x284060),
				}},
				DepthStencil: &gpu.DepthStencilAttachment{
					Texture:      sceneRT.Depth,
					DepthLoadOp:  gpu.LoadClear,
					DepthStoreOp: gpu.StoreStore,
					ClearDepth:   clearD,
				},
			})
			p.SetPipeline(pipe)
			p.SetBindGroup(0, camBuf.BindGroup())
			p.SetVertexBuffer(0, vb, 0)
			p.Draw(uint32(len(verts)/10), 0)
			p.End()
			dev.Submit(encScene.Finish())

			cfg := render3d.DefaultGTAOConfig()
			cfg.ProjMatrix = proj
			cfg.ReversedZ = tc.reversedZ
			cfg.Radius = 0.9
			cfg.Intensity = 1.6
			cfg.Power = 1.4
			cfg.SliceCount = 3
			cfg.StepsPerSlice = 4
			cfg.HalfRes = tc.halfRes
			cfg.BlurRadius = 1

			gtao, err := render3d.NewGTAOPass(nil, dev, render3d.GTAOPassOptions{
				Width:        w,
				Height:       h,
				ColorFormat:  gpu.FormatRGBA16Float,
				OutputFormat: gpu.FormatRGBA8Unorm,
				Config:       cfg,
			})
			if err != nil {
				t.Fatalf("NewGTAOPass: %v", err)
			}
			defer func() { _ = gtao.Close() }()

			run := func(multiBounce bool) *image.RGBA {
				c := gtao.Config()
				c.MultiBounce = multiBounce
				if err := gtao.SetConfig(c); err != nil {
					t.Fatalf("SetConfig: %v", err)
				}
				gtao.BeginFrame()
				enc := dev.BeginEncoder()
				if err := gtao.Apply(dev, enc, sceneRT.Color, sceneRT.Depth, nil, nil); err != nil {
					t.Fatalf("GTAOPass.Apply: %v", err)
				}
				dev.Submit(enc.Finish())
				if err := sr.LastError(); err != nil {
					t.Fatalf("software renderer: %v", err)
				}
				return sr.Image()
			}

			monoImg := run(false)
			creasePt, _, ok1 := cam.WorldToScreen(math3d.Vec3{X: 0.72, Y: 0.02, Z: 0.0}, w, h)
			openPt, _, ok2 := cam.WorldToScreen(math3d.Vec3{X: -1.6, Y: 0.02, Z: 0.8}, w, h)
			if !ok1 || !ok2 {
				t.Fatalf("projected points out of view")
			}
			cx, cy := int(creasePt.X), int(creasePt.Y)
			ox, oy := int(openPt.X), int(openPt.Y)
			creaseL := post3dRegionLumaMean(monoImg, max(0, cx-2), max(0, cy-2), min(w, cx+3), min(h, cy+3))
			openL := post3dRegionLumaMean(monoImg, max(0, ox-3), max(0, oy-3), min(w, ox+4), min(h, oy+4))
			if creaseL >= openL-0.04 {
				t.Errorf("%s: GTAO crease luma %.4f not darker than open floor %.4f", tc.name, creaseL, openL)
			}

			// Verify sky pixels stay unoccluded (near clear color 0x284060).
			skyPx := monoImg.RGBAAt(2, 2)
			if skyPx.R < 35 || skyPx.B < 85 {
				t.Errorf("%s: sky pixel darkened unexpectedly: %+v", tc.name, skyPx)
			}

			// Verify MultiBounce lifts saturated red channel in occluded crevices.
			mbImg := run(true)
			var monoR, mbR float64
			var cnt int
			for y := max(0, cy-2); y < min(h, cy+3); y++ {
				for x := max(0, cx-2); x < min(w, cx+3); x++ {
					monoR += float64(monoImg.RGBAAt(x, y).R)
					mbR += float64(mbImg.RGBAAt(x, y).R)
					cnt++
				}
			}
			if mbR <= monoR {
				t.Errorf("%s: MultiBounce did not brighten red crevice bounce: mbR=%.1f <= monoR=%.1f", tc.name, mbR, monoR)
			}
		})
	}
}

func TestGTAOHalfResBilateralEliminatesDepthEdgeHalo(t *testing.T) {
	const w, h = 96, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 0}, math3d.DegToRad(50), float32(w)/float32(h), 0.2, 30.0)
	cam.LookAt(math3d.Vec3{Z: -4}, math3d.Vec3Up())

	sceneRT, normTex := renderStepWallScene(t, dev, w, h, cam, false)
	defer func() { _ = sceneRT.Close() }()
	defer func() { _ = normTex.Close() }()

	cfg := render3d.GTAOConfigFromCamera(cam)
	cfg.Radius = 0.75
	cfg.Intensity = 2.0
	cfg.Power = 1.4
	cfg.HalfRes = true
	cfg.BlurRadius = 1
	cfg.DepthThreshold = 0.25

	gtao, err := render3d.NewGTAOPass(nil, dev, render3d.GTAOPassOptions{
		Width:        w,
		Height:       h,
		ColorFormat:  gpu.FormatRGBA16Float,
		OutputFormat: gpu.FormatRGBA8Unorm,
		Config:       cfg,
	})
	if err != nil {
		t.Fatalf("NewGTAOPass(HalfRes): %v", err)
	}
	defer func() { _ = gtao.Close() }()

	enc := dev.BeginEncoder()
	if err := gtao.Apply(dev, enc, sceneRT.Color, sceneRT.Depth, normTex, nil); err != nil {
		t.Fatalf("GTAOPass.Apply(HalfRes): %v", err)
	}
	dev.Submit(enc.Finish())
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	img := sr.Image()

	openWall := post3dRegionLumaMean(img, w-16, h/2-4, w-6, h/2+4)
	edgeWall := post3dRegionLumaMean(img, w/2+1, h/2-4, w/2+4, h/2+4)
	if edgeWall < openWall-0.03 {
		t.Errorf("HalfRes GTAO bilateral upsampling bled dark halo onto background wall: edge=%.4f vs open=%.4f", edgeWall, openWall)
	}
}

func TestGTAOPostComposerValidationScopeAndLeaks(t *testing.T) {
	before := render3d.ResourceSummary()

	const w, h = 32, 32
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	root := testNewRootScope(t)
	owner := testChildScope(root)
	transient := testChildScope(root)

	var gtao *render3d.GTAOPass
	var err error
	transient.Run(func() {
		gtao, err = render3d.NewGTAOPass(owner, dev, render3d.GTAOPassOptions{
			Width:        w,
			Height:       h,
			ColorFormat:  gpu.FormatRGBA16Float,
			OutputFormat: gpu.FormatRGBA8Unorm,
		})
	})
	if err != nil {
		t.Fatalf("NewGTAOPass: %v", err)
	}
	transient.Dispose()
	if !gtao.Valid() {
		t.Fatal("GTAOPass invalidated when transient scope disposed")
	}

	// Reject FormatStencil8 as depth texture.
	stencilTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label:     "stencil",
		Dimension: gpu.Dim2D,
		Width:     w,
		Height:    h,
		MipLevels: 1,
		Format:    gpu.FormatStencil8,
		Usage:     gpu.TextureSampled | gpu.TextureRenderAttachment,
	})
	if err == nil {
		defer func() { _ = stencilTex.Close() }()
		enc := dev.BeginEncoder()
		if _, err := gtao.ComputeAO(dev, enc, stencilTex, nil); !errors.Is(err, render3d.ErrInvalidPostProcess) {
			t.Errorf("ComputeAO(Stencil8) = %v, want ErrInvalidPostProcess", err)
		}
		_ = enc.Finish()
	}

	// Verify infinite ReversedZ config validation (Far = +Inf allowed when ReversedZ=true, rejected when false).
	infCfg := render3d.DefaultGTAOConfig()
	infCfg.Far = float32(math.Inf(1))
	infCfg.ReversedZ = false
	if err := infCfg.Validate(); err == nil {
		t.Error("expected Far=+Inf with ReversedZ=false to fail Validate")
	}
	infCfg.ReversedZ = true
	if err := infCfg.Validate(); err != nil {
		t.Errorf("expected Far=+Inf with ReversedZ=true to pass Validate: %v", err)
	}

	// Plug GTAOPass directly into PostComposer and run.
	composer, err := render3d.NewPostComposer(owner, dev, render3d.PostComposerOptions{
		Width:        w,
		Height:       h,
		OutputFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatalf("NewPostComposer: %v", err)
	}
	if err := composer.AddPass(gtao); err != nil {
		t.Fatalf("AddPass(gtao): %v", err)
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 3}, math3d.DegToRad(50), 1, 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	if err := composer.SetCamera(cam); err != nil {
		t.Fatalf("SetCamera: %v", err)
	}

	sceneRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label:       "comp.scene",
		Width:       w,
		Height:      h,
		ColorFormat: gpu.FormatRGBA16Float,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget: %v", err)
	}
	defer func() { _ = sceneRT.Close() }()

	composer.BeginFrame()
	enc := dev.BeginEncoder()
	p := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			Texture: sceneRT.Color, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x808080),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			Texture: sceneRT.Depth, DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 0.5,
		},
	})
	p.End()
	if err := composer.Execute(dev, enc, render3d.PostFrameInputs{
		SceneColor: sceneRT.Color,
		Depth:      sceneRT.Depth,
		Camera:     render3d.PostCameraUniformsFromCamera(cam),
	}); err != nil {
		t.Fatalf("PostComposer.Execute(gtao): %v", err)
	}
	dev.Submit(enc.Finish())
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}

	if err := composer.Close(); err != nil {
		t.Fatalf("composer.Close: %v", err)
	}
	owner.Dispose()

	after := render3d.ResourceSummary()
	if after != before {
		t.Errorf("GTAOPass leaked GPU resources: before=%+v after=%+v", before, after)
	}
}

// ============================================================================
// 3. SMAA + AASMAA
// ============================================================================

func TestAAModeSMAAAndParse(t *testing.T) {
	if got := render3d.AASMAA.String(); got != "smaa" {
		t.Errorf("AASMAA.String() = %q, want smaa", got)
	}
	if render3d.AASMAA.SampleCount() != 1 || render3d.AASMAA.IsMSAA() || render3d.AASMAA.UsesFXAA() || !render3d.AASMAA.UsesSMAA() {
		t.Errorf("unexpected AASMAA predicates: samples=%d msaa=%v fxaa=%v smaa=%v",
			render3d.AASMAA.SampleCount(), render3d.AASMAA.IsMSAA(), render3d.AASMAA.UsesFXAA(), render3d.AASMAA.UsesSMAA())
	}
	if err := render3d.AASMAA.Validate(); err != nil {
		t.Errorf("AASMAA.Validate() = %v", err)
	}
	if err := render3d.AAMode(99).Validate(); err == nil {
		t.Error("expected unknown AAMode to fail Validate")
	}
	for _, tc := range []struct {
		in   string
		want render3d.AAMode
		ok   bool
	}{
		{"", render3d.AANone, true},
		{"none", render3d.AANone, true},
		{"fxaa", render3d.AAFXAA, true},
		{"SMAA", render3d.AASMAA, true},
		{"msaa2x", render3d.AAMSAA2x, true},
		{"msaa4x", render3d.AAMSAA4x, true},
		{"taa", render3d.AANone, false},
	} {
		got, ok := render3d.ParseAAMode(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("ParseAAMode(%q) = (%v, %v), want (%v, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestSMAALUTDeterminismAndGeometry(t *testing.T) {
	area1 := render3d.GenerateSMAAAreaLUT()
	area2 := render3d.GenerateSMAAAreaLUT()
	if len(area1) != render3d.SMAAAreaLUTWidth*render3d.SMAAAreaLUTHeight*2 {
		t.Fatalf("area LUT len = %d, want %d", len(area1), render3d.SMAAAreaLUTWidth*render3d.SMAAAreaLUTHeight*2)
	}
	if !bytes.Equal(area1, area2) {
		t.Fatal("GenerateSMAAAreaLUT is not deterministic")
	}

	// Z-shape (e1=1, e2=3) at (left=0, right=0): exact triangle coverage (0.125, 0.125) -> ~32/255.
	zIdx := ((3*16+0)*render3d.SMAAAreaLUTWidth + (1*16 + 0)) * 2
	if math.Abs(float64(area1[zIdx+0])-32) > 1 || math.Abs(float64(area1[zIdx+1])-32) > 1 {
		t.Errorf("Z-shape (1,3) at (0,0) = (%d, %d), want (~32, ~32)", area1[zIdx+0], area1[zIdx+1])
	}

	// Checkerboard / T-junction (e1=4, e2=4) at (0,0): zero smoothing to preserve sharp textures.
	tIdx := ((4*16+0)*render3d.SMAAAreaLUTWidth + (4*16 + 0)) * 2
	if area1[tIdx+0] != 0 || area1[tIdx+1] != 0 {
		t.Errorf("T-junction (4,4) at (0,0) = (%d, %d), want (0, 0)", area1[tIdx+0], area1[tIdx+1])
	}

	search1 := render3d.GenerateSMAASearchLUT()
	search2 := render3d.GenerateSMAASearchLUT()
	if len(search1) != render3d.SMAASearchLUTWidth*render3d.SMAASearchLUTHeight {
		t.Fatalf("search LUT len = %d, want %d", len(search1), render3d.SMAASearchLUTWidth*render3d.SMAASearchLUTHeight)
	}
	if !bytes.Equal(search1, search2) {
		t.Fatal("GenerateSMAASearchLUT is not deterministic")
	}
	// When mainBits has both near (21) and far (7) active -> y = 28, cross = 0: both Left and Right return 2 (255).
	if search1[28*render3d.SMAASearchLUTWidth+0] != 255 || search1[28*render3d.SMAASearchLUTWidth+33] != 255 {
		t.Errorf("search LUT (0, 28) = (%d, %d), want (255, 255)",
			search1[28*render3d.SMAASearchLUTWidth+0], search1[28*render3d.SMAASearchLUTWidth+33])
	}
}

func TestSMAADiagonalSmoothingAndCheckerboardSharpnessVsFXAA(t *testing.T) {
	const w, h = 64, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	// 1. High-contrast shallow diagonal edge (slope 1/3 -> 3-pixel horizontal stair steps).
	diagTex := uploadRGBA8Tex(t, dev, "smaa.diag", w, h, func(x, y int) [4]byte {
		if float64(y) < 16.0+float64(x)/3.0 {
			return [4]byte{240, 240, 240, 255}
		}
		return [4]byte{20, 20, 20, 255}
	})
	defer func() { _ = diagTex.Close() }()

	smaa, err := render3d.NewSMAAPass(nil, dev, render3d.SMAAPassOptions{
		Width:        w,
		Height:       h,
		TargetFormat: gpu.FormatRGBA8Unorm,
		Config:       render3d.DefaultSMAAConfig(),
	})
	if err != nil {
		t.Fatalf("NewSMAAPass: %v", err)
	}
	defer func() { _ = smaa.Close() }()

	enc := dev.BeginEncoder()
	if err := smaa.Apply(dev, enc, diagTex, nil); err != nil {
		t.Fatalf("SMAAPass.Apply(diag): %v", err)
	}
	dev.Submit(enc.Finish())
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	smaaDiagImg := sr.Image()

	// Count intermediate anti-aliased gray pixels (strictly between dark 20 and bright 240).
	smoothedCount := 0
	for y := 4; y < h-4; y++ {
		for x := 4; x < w-4; x++ {
			v := smaaDiagImg.RGBAAt(x, y).R
			if v > 30 && v < 230 {
				smoothedCount++
			}
		}
	}
	if smoothedCount < 30 {
		t.Errorf("SMAAPass produced only %d anti-aliased transition pixels along diagonal edge, want >= 30", smoothedCount)
	}

	// Verify edges and weights intermediate textures were populated.
	edgesImg := readbackRGBA8(t, dev, smaa.EdgesTexture())
	weightsImg := readbackRGBA8(t, dev, smaa.WeightsTexture())
	var edgePx, weightPx int
	for y := 4; y < h-4; y++ {
		for x := 4; x < w-4; x++ {
			e := edgesImg.RGBAAt(x, y)
			if e.R > 0 || e.G > 0 {
				edgePx++
			}
			wt := weightsImg.RGBAAt(x, y)
			if wt.R > 0 || wt.G > 0 || wt.B > 0 || wt.A > 0 {
				weightPx++
			}
		}
	}
	if edgePx < 40 || weightPx < 25 {
		t.Errorf("SMAA intermediate textures sparse: edgePx=%d weightPx=%d", edgePx, weightPx)
	}

	// 2. Fine 1-pixel checkerboard texture: SMAA must preserve significantly higher sharpness than FXAA!
	checkTex := uploadRGBA8Tex(t, dev, "smaa.checker", w, h, func(x, y int) [4]byte {
		if (x+y)%2 == 0 {
			return [4]byte{235, 235, 235, 255}
		}
		return [4]byte{25, 25, 25, 255}
	})
	defer func() { _ = checkTex.Close() }()

	smaa.BeginFrame()
	enc2 := dev.BeginEncoder()
	if err := smaa.Apply(dev, enc2, checkTex, nil); err != nil {
		t.Fatalf("SMAAPass.Apply(checker): %v", err)
	}
	dev.Submit(enc2.Finish())
	smaaCheckImg := sr.Image()

	fxaa, err := render3d.NewFXAAPass(nil, dev, render3d.FXAAPassDesc{
		TargetFormat: gpu.FormatRGBA8Unorm,
		Options:      render3d.DefaultFXAAOptions(),
	})
	if err != nil {
		t.Fatalf("NewFXAAPass: %v", err)
	}
	defer func() { _ = fxaa.Close() }()

	enc3 := dev.BeginEncoder()
	if err := fxaa.Encode(enc3, checkTex, nil); err != nil {
		t.Fatalf("FXAAPass.Encode(checker): %v", err)
	}
	dev.Submit(enc3.Finish())
	fxaaCheckImg := sr.Image()

	// Measure checkerboard local contrast (average |pixel(x,y) - pixel(x+1,y)| in interior).
	checkerContrast := func(img *image.RGBA) float64 {
		var sum float64
		var n int
		for y := 8; y < h-8; y++ {
			for x := 8; x < w-9; x++ {
				sum += math.Abs(float64(img.RGBAAt(x, y).R) - float64(img.RGBAAt(x+1, y).R))
				n++
			}
		}
		return sum / float64(n)
	}

	smaaContrast := checkerContrast(smaaCheckImg)
	fxaaContrast := checkerContrast(fxaaCheckImg)
	if smaaContrast <= fxaaContrast+40.0 {
		t.Errorf("SMAA checkerboard contrast (%.1f) not meaningfully sharper than FXAA (%.1f)", smaaContrast, fxaaContrast)
	}
	if smaaContrast < 190.0 {
		t.Errorf("SMAA checkerboard contrast = %.1f, expected near-original sharpness (>= 190)", smaaContrast)
	}
}

func TestSMAAEdgeColorAlphaSRGBComposerAndLeaks(t *testing.T) {
	before := render3d.ResourceSummary()

	const w, h = 48, 48
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	root := testNewRootScope(t)
	owner := testChildScope(root)
	transient := testChildScope(root)

	var smaa *render3d.SMAAPass
	var err error
	transient.Run(func() {
		cfg := render3d.DefaultSMAAConfig()
		cfg.EdgeMode = render3d.SMAAEdgeColor
		smaa, err = render3d.NewSMAAPass(owner, dev, render3d.SMAAPassOptions{
			Width:        w,
			Height:       h,
			TargetFormat: gpu.FormatRGBA8Unorm,
			Config:       cfg,
		})
	})
	if err != nil {
		t.Fatalf("NewSMAAPass: %v", err)
	}
	transient.Dispose()
	if !smaa.Valid() {
		t.Fatal("SMAAPass invalidated when transient scope disposed")
	}

	// Isoluminant diagonal boundary with alpha = 128:
	// Red (255, 0, 0) luma ~0.2126 vs Green (0, 76, 0) luma ~0.2130!
	isoTex := uploadRGBA8Tex(t, dev, "smaa.iso", w, h, func(x, y int) [4]byte {
		if float64(y) < 12.0+float64(x)/3.0 {
			return [4]byte{255, 0, 0, 128}
		}
		return [4]byte{0, 76, 0, 128}
	})
	defer func() { _ = isoTex.Close() }()

	// Test sRGB target parity (no double-gamma) and alpha preservation.
	srgbRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label:       "smaa.srgb",
		Width:       w,
		Height:      h,
		ColorFormat: gpu.FormatRGBA8UnormSRGB,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget sRGB: %v", err)
	}
	defer func() { _ = srgbRT.Close() }()

	smaa.BeginFrame()
	enc := dev.BeginEncoder()
	if err := smaa.Apply(dev, enc, isoTex, srgbRT.Color); err != nil {
		t.Fatalf("SMAAPass.Apply(sRGB): %v", err)
	}
	dev.Submit(enc.Finish())
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}

	srgbImg := readbackRGBA8(t, dev, srgbRT.Color)
	// Alpha must stay 128 everywhere; green region stored in sRGB should stay close to 76 (not double-encoded to ~145!).
	greenPx := srgbImg.RGBAAt(4, h-4)
	if greenPx.A < 126 || greenPx.A > 130 {
		t.Errorf("SMAA did not preserve alpha: got %d, want 128", greenPx.A)
	}
	if math.Abs(float64(greenPx.G)-76.0) > 6.0 {
		t.Errorf("SMAA sRGB target double-gamma detected: green=%d, want ~76", greenPx.G)
	}

	// Plug SMAAPass into PostComposer and exercise all quality presets + Resize.
	composer, err := render3d.NewPostComposer(owner, dev, render3d.PostComposerOptions{
		Width:        w,
		Height:       h,
		OutputFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatalf("NewPostComposer: %v", err)
	}
	if err := composer.AddPass(smaa); err != nil {
		t.Fatalf("AddPass(smaa): %v", err)
	}
	for _, q := range []render3d.SMAAQuality{
		render3d.SMAAQualityLow,
		render3d.SMAAQualityMedium,
		render3d.SMAAQualityHigh,
		render3d.SMAAQualityUltra,
	} {
		cfg := render3d.SMAAConfig{Quality: q, EdgeMode: render3d.SMAAEdgeColor}
		if err := smaa.SetConfig(cfg); err != nil {
			t.Fatalf("SetConfig(%s): %v", q, err)
		}
		composer.BeginFrame()
		e := dev.BeginEncoder()
		if err := composer.Execute(dev, e, render3d.PostFrameInputs{SceneColor: isoTex}); err != nil {
			t.Fatalf("PostComposer.Execute(smaa %s): %v", q, err)
		}
		dev.Submit(e.Finish())
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer (%s): %v", q, err)
		}
	}

	if err := composer.Resize(dev, 32, 32); err != nil {
		t.Fatalf("composer.Resize: %v", err)
	}
	if err := composer.Close(); err != nil {
		t.Fatalf("composer.Close: %v", err)
	}
	owner.Dispose()

	after := render3d.ResourceSummary()
	if after != before {
		t.Errorf("SMAAPass leaked GPU resources: before=%+v after=%+v", before, after)
	}
}
