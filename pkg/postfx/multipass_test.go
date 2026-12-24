package postfx_test

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/postfx"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// renderPipelineGPU renders p.Draw, its whole OffscreenCanvas stage graph, through nsgotest.Render on the real GPU.
func renderPipelineGPU(t *testing.T, p *postfx.Pipeline, frame *image.RGBA, w, h int, uniforms []core.Uniforms, textures []core.ImageSource) *image.RGBA {
	t.Helper()
	size := core.Size{Width: core.Points(w), Height: core.Points(h)}
	d := &core.Drawing{}
	p.Draw(d, core.ImageSource{Pixels: frame, Size: size, Version: 1}, core.Bounds{Size: size}, uniforms, textures)
	out, err := nsgotest.Render(d, size, 1)
	if err != nil {
		t.Fatalf("nsgotest.Render pipeline: %v", err)
	}
	return out
}

func renderBloomGPU(t *testing.T, bp *postfx.BloomPipeline, frame *image.RGBA, w, h int) *image.RGBA {
	t.Helper()
	size := core.Size{Width: core.Points(w), Height: core.Points(h)}
	d := &core.Drawing{}
	bp.Draw(d, core.ImageSource{Pixels: frame, Size: size, Version: 1}, core.Bounds{Size: size})
	out, err := nsgotest.Render(d, size, 1)
	if err != nil {
		t.Fatalf("nsgotest.Render bloom pipeline: %v", err)
	}
	return out
}

func makeRichScene(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			r := uint8((x * 220) / max(w-1, 1))
			g := uint8((y * 220) / max(h-1, 1))
			b := uint8(40 + ((x+y)*180)/max(w+h-2, 1))
			img.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}
	// Bright crisp center square and a translucent stripe.
	draw.Draw(img, image.Rect(w/3, h/3, w/3+6, h/3+6), image.NewUniform(color.RGBA{255, 240, 200, 255}), image.Point{}, draw.Src)
	for y := 2; y < h-2; y++ {
		img.SetRGBA(w-4, y, color.RGBA{90, 45, 110, 140})
	}
	return img
}

// --- 1. Multi-pass ping-pong barrier: 2N vs N^2 taps & CPU/GPU pixel parity ---

func TestMultiPassBarrierRuns2NTapsInsteadOfNSquaredAndMatchesGPU(t *testing.T) {
	const tapsN = 5
	const fiveTapHSource = `package main

func Effect(pos vec2) vec4 {
	size := InputSize()
	lo := vec2(0.5, 0.5)
	hi := max(size-vec2(0.5, 0.5), lo)
	acc := vec4(0.0)
	for i := 0; i < 5; i++ {
		d := float(i) - 2.0
		acc += Input(clamp(pos+vec2(d, 0.0), lo, hi))
	}
	return acc * 0.2
}
`
	const fiveTapVSource = `package main

func Effect(pos vec2) vec4 {
	size := InputSize()
	lo := vec2(0.5, 0.5)
	hi := max(size-vec2(0.5, 0.5), lo)
	acc := vec4(0.0)
	for i := 0; i < 5; i++ {
		d := float(i) - 2.0
		acc += Input(clamp(pos+vec2(0.0, d), lo, hi))
	}
	return acc * 0.2
}
`

	var hTaps, vTaps atomic.Int64
	makeBox1D := func(name, src string, dx, dy float64, counter *atomic.Int64, barrier bool) postfx.Effect {
		return postfx.Effect{
			Name:    name,
			Source:  src,
			Barrier: barrier,
			Reference: func(in postfx.Input, _ core.Uniforms, x, y float64) [4]float64 {
				w, h := in.Size()
				maxX, maxY := math.Max(w-0.5, 0.5), math.Max(h-0.5, 0.5)
				var acc [4]float64
				for i := range tapsN {
					counter.Add(1)
					d := float64(i - 2)
					sx := math.Min(math.Max(x+dx*d, 0.5), maxX)
					sy := math.Min(math.Max(y+dy*d, 0.5), maxY)
					c := in.At(sx, sy)
					for ch := range 4 {
						acc[ch] += c[ch]
					}
				}
				for ch := range 4 {
					acc[ch] *= 0.2
				}
				return acc
			},
		}
	}

	const w, h = 16, 12
	frame := makeRichScene(w, h)

	// Without barrier: fused single-pass chain calls pass 0 once per pass-1 tap -> N^2 taps.
	fusedChain := postfx.MustCompile(
		makeBox1D("box-h", fiveTapHSource, 1, 0, &hTaps, false),
		makeBox1D("box-v", fiveTapVSource, 0, 1, &vTaps, false),
	)
	if fusedChain.MultiPass() || fusedChain.PassCount() != 1 {
		t.Fatalf("fused chain MultiPass=%v PassCount=%d, want false / 1", fusedChain.MultiPass(), fusedChain.PassCount())
	}
	if !strings.Contains(fusedChain.Source(), "p0_Effect(") {
		t.Fatalf("fused chain should inline p0_Effect calls:\n%s", fusedChain.Source())
	}
	hTaps.Store(0)
	vTaps.Store(0)
	if _, err := fusedChain.Reference(frame, w, h, nil); err != nil {
		t.Fatal(err)
	}
	wantFusedHTaps := int64(w * h * tapsN * tapsN) // N^2 = 25 per pixel
	if got := hTaps.Load(); got != wantFusedHTaps {
		t.Fatalf("fused pass-0 taps = %d, want %d (N^2 per pixel)", got, wantFusedHTaps)
	}

	// With barrier: multi-pass executes 2N taps total (N per pass) and does not inline p0_Effect.
	barrierPipe := postfx.MustCompilePipeline(
		makeBox1D("box-h", fiveTapHSource, 1, 0, &hTaps, false),
		makeBox1D("box-v", fiveTapVSource, 0, 1, &vTaps, true),
	)
	defer barrierPipe.Dispose()
	if barrierPipe.PassCount() != 2 {
		t.Fatalf("barrier pipeline PassCount = %d, want 2", barrierPipe.PassCount())
	}
	if strings.Contains(barrierPipe.PassSource(1), "p0_Effect") && strings.Contains(barrierPipe.PassSource(1), "vec2(d, 0.0)") {
		t.Fatalf("pass 1 should sample intermediate image0At, not fuse pass 0:\n%s", barrierPipe.PassSource(1))
	}
	if !strings.Contains(barrierPipe.PassSource(1), "image0At(") {
		t.Fatalf("pass 1 source missing image0At:\n%s", barrierPipe.PassSource(1))
	}
	hTaps.Store(0)
	vTaps.Store(0)
	ref, err := barrierPipe.Reference(frame, w, h, nil)
	if err != nil {
		t.Fatal(err)
	}
	wantPerPass := int64(w * h * tapsN)
	if hTaps.Load() != wantPerPass || vTaps.Load() != wantPerPass {
		t.Fatalf("barrier taps h=%d v=%d, want %d each (total 2N=%d per pixel)", hTaps.Load(), vTaps.Load(), wantPerPass, 2*tapsN)
	}

	// GPU multi-pass render must match CPU Reference across the barrier!
	if hasShaderCompiler && supportsWindowlessCanvasShaders(t) {
		gpu := renderPipelineGPU(t, barrierPipe, frame, w, h, nil, nil)
		assertImageNear(t, "barrier-2N GPU vs Reference", gpu, ref, 2)
	}
}

func TestMultiPassResolutionScaleAndLifecycleGuards(t *testing.T) {
	// ResolutionScale edge cases: <=0, >1, NaN, Inf all sanitize to 1.
	for _, badScale := range []float32{0, -0.5, 1.5, float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1))} {
		e := postfx.FlashEffect()
		e.ResolutionScale = badScale
		c := postfx.MustCompile(e)
		if c.MultiPass() || c.PassScale(0) != 1 {
			t.Fatalf("scale %v -> MultiPass=%v PassScale=%v, want false / 1", badScale, c.MultiPass(), c.PassScale(0))
		}
	}

	// Half-resolution stage followed by full-resolution pass.
	halfBlur := postfx.BlurEffect()
	halfBlur.ResolutionScale = 0.5
	fullFlash := postfx.FlashEffect()
	fullFlash.Barrier = true
	fullFlash.ResolutionScale = 1.0

	pipe := postfx.MustCompilePipeline(halfBlur, fullFlash)
	if pipe.PassCount() != 2 || pipe.PassScale(0) != 0.5 || pipe.PassScale(1) != 1 {
		t.Fatalf("PassCount=%d scales=(%v, %v), want 2 (0.5, 1)", pipe.PassCount(), pipe.PassScale(0), pipe.PassScale(1))
	}

	// An odd frame keeps the half-scale stage off the frame's texel edges: a 2:1 downscale of an even frame puts every stage pixel center on the corner of four frame texels (pos = 2*px + 1), where a nearest read takes whichever neighbour the GPU's float rounding gives (AMD Metal takes a different one from Apple's and from Reference). 33x25 maps to a 17x13 stage, whose centers sit at least 1/34 of a texel from any edge in both directions.
	const w, h = 33, 25
	frame := makeRichScene(w, h)
	uniforms := []core.Uniforms{
		{"Radius": 2.0, "Direction": []float32{1, 0}},
		{"Amount": 0.25, "Color": core.RGB(0x80c0ff)},
	}
	ref, err := pipe.Reference(frame, w, h, uniforms)
	if err != nil {
		t.Fatal(err)
	}
	if hasShaderCompiler && supportsWindowlessCanvasShaders(t) {
		gpu := renderPipelineGPU(t, pipe, frame, w, h, uniforms, nil)
		assertImageNear(t, "half-scale-then-full GPU vs Reference", gpu, ref, 2)
	}

	// Resize lifecycle tracking + edge-case Draw guards.
	src := core.ImageSource{Pixels: frame, Size: core.Size{Width: w, Height: h}, Version: 1}
	d := &core.Drawing{}
	// Zero/negative/NaN/Inf target dimensions are safe no-ops.
	for _, b := range []core.Bounds{
		{Size: core.Size{Width: 0, Height: 24}},
		{Size: core.Size{Width: 32, Height: -4}},
		{Size: core.Size{Width: core.Points(math.NaN()), Height: 24}},
		{Size: core.Size{Width: 32, Height: core.Points(math.Inf(1))}},
	} {
		pipe.Draw(d, src, b, uniforms, nil)
	}
	if len(d.Ops) != 0 {
		t.Fatalf("invalid bounds recorded %d ops, want 0", len(d.Ops))
	}
	// Zero ImageSource & nil Drawing are safe no-ops.
	pipe.Draw(nil, src, core.Bounds{Size: core.Size{Width: w, Height: h}}, uniforms, nil)
	pipe.Draw(d, core.ImageSource{}, core.Bounds{Size: core.Size{Width: w, Height: h}}, uniforms, nil)

	// Same size repeated -> ResizeCount stays 0.
	pipe.Draw(d, src, core.Bounds{Size: core.Size{Width: w, Height: h}}, uniforms, nil)
	beforeResize := pipe.ResizeCount()
	pipe.Draw(d, src, core.Bounds{Size: core.Size{Width: w, Height: h}}, uniforms, nil)
	if pipe.ResizeCount() != beforeResize {
		t.Fatalf("same-size Draw incremented ResizeCount: %d -> %d", beforeResize, pipe.ResizeCount())
	}
	// Resize to 48x36 -> ResizeCount increments on GPU builds (when slots are used).
	pipe.Draw(d, src, core.Bounds{Size: core.Size{Width: 48, Height: 36}}, uniforms, nil)
	if hasShaderCompiler && pipe.ResizeCount() != beforeResize+1 {
		t.Fatalf("resized Draw ResizeCount = %d, want %d", pipe.ResizeCount(), beforeResize+1)
	}

	// Verify final-stage ResolutionScale < 1 matches Reference.
	onlyHalf := postfx.BlurEffect()
	onlyHalf.ResolutionScale = 0.5
	halfPipe := postfx.MustCompilePipeline(onlyHalf)
	defer halfPipe.Dispose()
	refHalf, err := halfPipe.Reference(frame, w, h, []core.Uniforms{{"Radius": 2.0, "Direction": []float32{1, 0}}})
	if err != nil {
		t.Fatal(err)
	}
	if hasShaderCompiler && supportsWindowlessCanvasShaders(t) {
		gpuHalf := renderPipelineGPU(t, halfPipe, frame, w, h, []core.Uniforms{{"Radius": 2.0, "Direction": []float32{1, 0}}}, nil)
		assertImageNear(t, "final-stage half-scale GPU vs Reference", gpuHalf, refHalf, 2)
	}

	// Empty pipeline & nil pipeline safety.
	emptyPipe := postfx.MustCompilePipeline()
	emptyRef, err := emptyPipe.Reference(frame, w, h, nil)
	if err != nil || !slices.Equal(emptyRef.Pix, frame.Pix) {
		t.Fatalf("empty pipeline Reference err=%v, equal=%v", err, emptyRef != nil && slices.Equal(emptyRef.Pix, frame.Pix))
	}
	dEmpty := &core.Drawing{}
	emptyPipe.Draw(dEmpty, src, core.Bounds{Size: core.Size{Width: w, Height: h}}, nil, nil)
	if len(dEmpty.Ops) == 0 || dEmpty.Shaded() {
		t.Fatalf("empty pipeline Draw ops=%d shaded=%v, want plain unshaded DrawImageIn", len(dEmpty.Ops), dEmpty.Shaded())
	}
	emptyZero, err := emptyPipe.Reference(frame, 0, -5, nil)
	if err != nil || emptyZero.Rect.Dx() != 0 || emptyZero.Rect.Dy() != 0 {
		t.Fatalf("zero-dim Reference = %v, err=%v", emptyZero.Rect, err)
	}

	// Dispose idempotency + post-Dispose Draw no-op.
	if pipe.Disposed() {
		t.Fatal("pipeline reported Disposed before Dispose()")
	}
	pipe.Dispose()
	pipe.Dispose() // idempotent
	if !pipe.Disposed() {
		t.Fatal("pipeline not Disposed after Dispose()")
	}
	dAfter := &core.Drawing{}
	pipe.Draw(dAfter, src, core.Bounds{Size: core.Size{Width: 32, Height: 24}}, uniforms, nil)
	if len(dAfter.Ops) != 0 {
		t.Fatalf("Draw after Dispose recorded %d ops, want 0", len(dAfter.Ops))
	}
}

func TestPipelineNoShaderFallback(t *testing.T) {
	if hasShaderCompiler {
		t.Skip("nsgo_noshader fallback assertion runs under -tags nsgo_noshader")
	}
	pipe, uniforms, err := postfx.NewBlurPipeline(postfx.BlurConfig{Mode: postfx.BlurGaussian, Radius: 3, Passes: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer pipe.Dispose()
	if pipe.HasShaders() {
		t.Fatal("expected HasShaders() == false under nsgo_noshader")
	}
	frame := makeRichScene(16, 12)
	d := &core.Drawing{}
	size := core.Size{Width: 16, Height: 12}
	pipe.Draw(d, core.ImageSource{Pixels: frame, Size: size, Version: 1}, core.Bounds{Size: size}, uniforms, nil)
	if d.Shaded() {
		t.Fatal("nsgo_noshader Pipeline.Draw must not record shader ops")
	}
	if len(d.Ops) == 0 {
		t.Fatal("nsgo_noshader Pipeline.Draw recorded 0 ops, want fallback image draw")
	}
	// CPU Reference still matches identically.
	ref, err := pipe.Reference(frame, 16, 12, uniforms)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Equal(ref.Pix, frame.Pix) {
		t.Fatal("blur reference under nsgo_noshader did not blur the frame")
	}
}

// --- 2. Separable Gaussian & Dual-Kawase Blur ---

func TestBlurGaussianAndKawase(t *testing.T) {
	const w, h = 32, 24
	frame := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(frame, frame.Rect, image.NewUniform(color.RGBA{10, 10, 20, 255}), image.Point{}, draw.Src)
	draw.Draw(frame, image.Rect(14, 10, 18, 14), image.NewUniform(color.RGBA{255, 255, 255, 255}), image.Point{}, draw.Src)

	// Radius 0, negative, NaN, Inf -> exact identity for both modes.
	for _, mode := range []postfx.BlurMode{postfx.BlurGaussian, postfx.BlurKawase} {
		for _, r := range []float32{0, -3, float32(math.NaN()), float32(math.Inf(1))} {
			p, u, err := postfx.NewBlurPipeline(postfx.BlurConfig{Mode: mode, Radius: r, Passes: 2})
			if err != nil {
				t.Fatalf("mode %d radius %v: %v", mode, r, err)
			}
			got, err := p.Reference(frame, w, h, u)
			p.Dispose()
			if err != nil {
				t.Fatalf("mode %d radius %v ref: %v", mode, r, err)
			}
			if !slices.Equal(got.Pix, frame.Pix) {
				t.Fatalf("mode %d radius %v changed the frame", mode, r)
			}
		}
	}

	// Separable Gaussian: smooth falloff + multi-pass spreads wider + GPU parity.
	p1, u1, err := postfx.NewBlurPipeline(postfx.BlurConfig{Mode: postfx.BlurGaussian, Radius: 4, Passes: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer p1.Dispose()
	if p1.PassCount() != 2 {
		t.Fatalf("Gaussian 1-pass PassCount = %d, want 2 (H + V)", p1.PassCount())
	}
	g1, err := p1.Reference(frame, w, h, u1)
	if err != nil {
		t.Fatal(err)
	}
	// Smooth monotonic falloff moving right from center square.
	cCenter := luma(g1.RGBAAt(16, 12))
	cNear := luma(g1.RGBAAt(19, 12))
	cFar := luma(g1.RGBAAt(22, 12))
	if !(cCenter > cNear && cNear > cFar && cNear > luma(frame.RGBAAt(19, 12))+5) {
		t.Fatalf("Gaussian falloff not smooth: center=%.1f near=%.1f far=%.1f", cCenter, cNear, cFar)
	}

	p2, u2, err := postfx.NewBlurPipeline(postfx.BlurConfig{Mode: postfx.BlurGaussian, Radius: 4, Passes: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer p2.Dispose()
	if p2.PassCount() != 4 {
		t.Fatalf("Gaussian 2-pass PassCount = %d, want 4", p2.PassCount())
	}
	g2, err := p2.Reference(frame, w, h, u2)
	if err != nil {
		t.Fatal(err)
	}
	// Second pass spreads more light farther out and softens the peak.
	if !(luma(g2.RGBAAt(16, 12)) < cCenter && luma(g2.RGBAAt(22, 12)) > cFar) {
		t.Fatalf("2-pass Gaussian did not spread wider than 1-pass: peak %.1f vs %.1f, far %.1f vs %.1f",
			luma(g2.RGBAAt(16, 12)), cCenter, luma(g2.RGBAAt(22, 12)), cFar)
	}

	// Dual-Kawase pyramid blur.
	pk, uk, err := postfx.NewBlurPipeline(postfx.BlurConfig{Mode: postfx.BlurKawase, Radius: 3, Passes: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer pk.Dispose()
	if pk.PassCount() != 4 {
		t.Fatalf("Kawase 2-level PassCount = %d, want 4 (2 down + 2 up)", pk.PassCount())
	}
	gk, err := pk.Reference(frame, w, h, uk)
	if err != nil {
		t.Fatal(err)
	}
	if !(luma(gk.RGBAAt(18, 12)) > luma(gk.RGBAAt(22, 12)) &&
		luma(gk.RGBAAt(22, 12)) > luma(frame.RGBAAt(22, 12))+3 &&
		math.Abs(luma(gk.RGBAAt(18, 12))-luma(gk.RGBAAt(16, 14))) < 0.5 &&
		math.Abs(luma(gk.RGBAAt(22, 12))-luma(gk.RGBAAt(16, 18))) < 0.5) {
		t.Fatalf("Kawase blur did not spread smoothly and symmetrically: nearRight=%.1f nearDown=%.1f farRight=%.1f farDown=%.1f",
			luma(gk.RGBAAt(18, 12)), luma(gk.RGBAAt(16, 14)), luma(gk.RGBAAt(22, 12)), luma(gk.RGBAAt(16, 18)))
	}

	if hasShaderCompiler && supportsWindowlessCanvasShaders(t) {
		gpuG1 := renderPipelineGPU(t, p1, frame, w, h, u1, nil)
		assertImageNear(t, "Gaussian blur GPU vs Reference", gpuG1, g1, 2)

		gpuK := renderPipelineGPU(t, pk, frame, w, h, uk, nil)
		assertImageNear(t, "Kawase blur GPU vs Reference", gpuK, gk, 2)
	}
}

func TestKawaseBlurKeepsMirrorSymmetryAtWholeOffsetEdges(t *testing.T) {
	// Radius 3 over 2 passes gives Offset 1.5, so Offset+0.5 is whole and the downsample's outer taps fell exactly on pixel edges. Reference then read the pixel past the edge on both sides, reaching 2.5 pixels right and down but 1.5 left and up, and a GPU read either neighbour by its float rounding. A mirror-symmetric frame must blur to a mirror-symmetric picture; the tolerance of 1 only absorbs the order in which mirrored taps are summed.
	const w, h = 32, 24
	frame := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(frame, frame.Rect, image.NewUniform(color.RGBA{A: 255}), image.Point{}, draw.Src)
	draw.Draw(frame, image.Rect(w/2-2, h/2-2, w/2+2, h/2+2), image.NewUniform(color.RGBA{R: 255, G: 255, B: 255, A: 255}), image.Point{}, draw.Src)
	near := func(a, b color.RGBA) bool {
		d := func(x, y uint8) int { return max(int(x)-int(y), int(y)-int(x)) }
		return max(d(a.R, b.R), d(a.G, b.G), d(a.B, b.B), d(a.A, b.A)) <= 1
	}
	for _, offsetCase := range []struct {
		radius float32
		passes int
	}{{3, 2}, {1, 2}, {4.5, 3}} {
		p, u, err := postfx.NewBlurPipeline(postfx.BlurConfig{Mode: postfx.BlurKawase, Radius: offsetCase.radius, Passes: offsetCase.passes})
		if err != nil {
			t.Fatal(err)
		}
		got, err := p.Reference(frame, w, h, u)
		p.Dispose()
		if err != nil {
			t.Fatal(err)
		}
		for y := range h {
			for x := range w {
				c := got.RGBAAt(x, y)
				if m := got.RGBAAt(w-1-x, y); !near(m, c) {
					t.Fatalf("radius %v over %d passes: (%d,%d)=%v but its horizontal mirror (%d,%d)=%v", offsetCase.radius, offsetCase.passes, x, y, c, w-1-x, y, m)
				}
				if m := got.RGBAAt(x, h-1-y); !near(m, c) {
					t.Fatalf("radius %v over %d passes: (%d,%d)=%v but its vertical mirror (%d,%d)=%v", offsetCase.radius, offsetCase.passes, x, y, c, x, h-1-y, m)
				}
			}
		}
	}
}

// --- 3. Multi-pass Mip-Chain 2D Bloom ---

func TestMultiPassBloomPipeline(t *testing.T) {
	const w, h = 64, 48
	frame := image.NewRGBA(image.Rect(0, 0, w, h))
	// Dark night sky well below threshold.
	draw.Draw(frame, frame.Rect, image.NewUniform(color.RGBA{12, 16, 28, 255}), image.Point{}, draw.Src)
	// Bright 6x6 white core.
	draw.Draw(frame, image.Rect(16, 18, 22, 24), image.NewUniform(color.RGBA{255, 255, 255, 255}), image.Point{}, draw.Src)
	// Mid-gray block below threshold (luminance 0.35 < 0.7).
	draw.Draw(frame, image.Rect(46, 30, 58, 42), image.NewUniform(color.RGBA{90, 90, 90, 255}), image.Point{}, draw.Src)

	cfg := postfx.BloomConfig{
		Threshold: 0.7,
		SoftKnee:  0.1,
		Intensity: 1.8,
		Radius:    1.2,
		Scatter:   0.7,
		MipLevels: 4,
	}
	bp := postfx.MustNewBloomPipeline(cfg)
	defer bp.Dispose()
	if bp.Pipeline().PassCount() != 8 { // 1 extract + 3 down + 3 up + 1 composite
		t.Fatalf("BloomPipeline(4 levels) PassCount = %d, want 8", bp.Pipeline().PassCount())
	}
	ref, err := bp.Reference(frame, w, h)
	if err != nil {
		t.Fatal(err)
	}

	// Bright core produces smooth halo around it.
	if !(luma(ref.RGBAAt(24, 21)) > luma(frame.RGBAAt(24, 21))+8) {
		t.Fatalf("pixel near bright core did not bloom: got %.1f, frame %.1f", luma(ref.RGBAAt(24, 21)), luma(frame.RGBAAt(24, 21)))
	}
	if !(luma(ref.RGBAAt(23, 21)) > luma(ref.RGBAAt(27, 21))) {
		t.Fatalf("bloom halo did not decay smoothly: near=%.1f far=%.1f", luma(ref.RGBAAt(23, 21)), luma(ref.RGBAAt(27, 21)))
	}
	// Far dark corner and below-threshold gray block far from the lamp stay untouched.
	for _, pt := range [][2]int{{60, 4}, {54, 38}} {
		if got, want := ref.RGBAAt(pt[0], pt[1]), frame.RGBAAt(pt[0], pt[1]); got != want {
			t.Fatalf("far dark/below-threshold pixel (%d,%d) lifted: got %v, want %v", pt[0], pt[1], got, want)
		}
	}
	// A dark-only scene (entirely below threshold) must have ZERO pixel lift anywhere.
	darkOnly := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(darkOnly, darkOnly.Rect, image.NewUniform(color.RGBA{12, 16, 28, 255}), image.Point{}, draw.Src)
	draw.Draw(darkOnly, image.Rect(10, 10, 30, 30), image.NewUniform(color.RGBA{120, 120, 120, 255}), image.Point{}, draw.Src)
	darkRef, err := bp.Reference(darkOnly, w, h)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(darkRef.Pix, darkOnly.Pix) {
		t.Fatal("BloomPipeline lifted a scene whose pixels are all below Threshold")
	}

	// GPU multi-pass render must match CPU Reference!
	if hasShaderCompiler && supportsWindowlessCanvasShaders(t) {
		gpu := renderBloomGPU(t, bp, frame, w, h)
		assertImageNear(t, "BloomPipeline GPU vs Reference", gpu, ref, 3)
	}

	// SetConfig with Intensity 0 or NaN disables bloom -> exact identity.
	for _, intensity := range []float32{0, -1, float32(math.NaN())} {
		offCfg := cfg
		offCfg.Intensity = intensity
		bp.SetConfig(offCfg)
		got, err := bp.Reference(frame, w, h)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got.Pix, frame.Pix) {
			t.Fatalf("BloomPipeline Intensity=%v changed the frame", intensity)
		}
	}
}

// --- 4. ColorMatrixEffect ---

func TestColorMatrixEffectAndPremultipliedAlpha(t *testing.T) {
	frame := image.NewRGBA(image.Rect(0, 0, 8, 4))
	// Pixel (0,0): opaque red (200, 40, 20, 255)
	// Pixel (1,0): semi-transparent green (premultiplied: straight (40, 200, 60) at alpha 128 -> (20, 100, 30, 128))
	// Pixel (2,0): fully transparent (0, 0, 0, 0)
	// Pixel (3,0): mid gray (128, 128, 128, 255)
	frame.SetRGBA(0, 0, color.RGBA{200, 40, 20, 255})
	frame.SetRGBA(1, 0, color.RGBA{20, 100, 30, 128})
	frame.SetRGBA(2, 0, color.RGBA{0, 0, 0, 0})
	frame.SetRGBA(3, 0, color.RGBA{128, 128, 128, 255})
	for y := 1; y < 4; y++ {
		for x := range 8 {
			frame.SetRGBA(x, y, color.RGBA{uint8(x * 30), uint8(y * 70), 180, 255})
		}
	}

	chain := postfx.MustCompile(postfx.ColorMatrixEffect())
	pipe := postfx.NewPipeline(chain)
	defer pipe.Dispose()

	// Identity & nil uniforms match input exactly.
	for name, u := range map[string][]core.Uniforms{
		"nil":      nil,
		"identity": {postfx.IdentityColorMatrix().Uniforms()},
		"zero-amt": {postfx.InvertColorMatrix().UniformsWithAmount(0)},
	} {
		got, err := chain.Reference(frame, 8, 4, u)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got.Pix, frame.Pix) {
			t.Fatalf("ColorMatrix %s changed pixels", name)
		}
	}

	// Brightness preserves transparent pixels (0,0,0,0) and premultiplied invariants (RGB <= A).
	brightU := []core.Uniforms{postfx.BrightnessColorMatrix(0.25).Uniforms()}
	bright, err := chain.Reference(frame, 8, 4, brightU)
	if err != nil {
		t.Fatal(err)
	}
	if px := bright.RGBAAt(2, 0); px != (color.RGBA{0, 0, 0, 0}) {
		t.Fatalf("transparent pixel turned non-transparent under Brightness: %v", px)
	}
	if px := bright.RGBAAt(1, 0); px.A != 128 || px.R > px.A || px.G > px.A || px.B > px.A {
		t.Fatalf("semi-transparent pixel broke premultiplied invariant: %v", px)
	}
	if bright.RGBAAt(0, 0).R <= frame.RGBAAt(0, 0).R+40 {
		t.Fatalf("Brightness(+0.25) did not brighten opaque red: %v", bright.RGBAAt(0, 0))
	}

	// Saturation(0) matches GrayscaleColorMatrix().
	sat0, err := chain.Reference(frame, 8, 4, []core.Uniforms{postfx.SaturationColorMatrix(0).Uniforms()})
	if err != nil {
		t.Fatal(err)
	}
	gray, err := chain.Reference(frame, 8, 4, []core.Uniforms{postfx.GrayscaleColorMatrix().Uniforms()})
	if err != nil {
		t.Fatal(err)
	}
	assertImageNear(t, "Saturation(0) vs Grayscale", sat0, gray, 1)

	// Contrast, HueRotate, Sepia, and Mul composition.
	composed := postfx.BrightnessColorMatrix(0.08).
		Mul(postfx.ContrastColorMatrix(1.25)).
		Mul(postfx.SaturationColorMatrix(1.2)).
		Mul(postfx.HueRotateColorMatrix(0.5)).
		Mul(postfx.SepiaColorMatrix(0.35))
	compU := []core.Uniforms{composed.Uniforms()}
	compRef, err := chain.Reference(frame, 8, 4, compU)
	if err != nil {
		t.Fatal(err)
	}
	// Verify NaN/Inf safety in matrix uniforms.
	badMat := postfx.IdentityColorMatrix()
	badMat[0] = float32(math.NaN())
	badMat[4] = float32(math.Inf(1))
	if _, err := chain.Reference(frame, 8, 4, []core.Uniforms{badMat.UniformsWithAmount(float32(math.NaN()))}); err != nil {
		t.Fatal(err)
	}

	if hasShaderCompiler && supportsWindowlessCanvasShaders(t) {
		gpu := renderPipelineGPU(t, pipe, frame, 8, 4, compU, nil)
		assertImageNear(t, "ColorMatrix GPU vs Reference", gpu, compRef, 1)
	}
}

// --- 5. ColorLUTEffect (2D Strip + Hald CLUT) ---

func TestColorLUTStripAndHaldCLUT(t *testing.T) {
	// ValidateColorLUT accepts valid Strip & Hald images and rejects invalid/nil.
	if _, _, err := postfx.ValidateColorLUT(nil); err == nil {
		t.Fatal("ValidateColorLUT(nil) succeeded")
	}
	if _, _, err := postfx.ValidateColorLUT(image.NewRGBA(image.Rect(0, 0, 10, 10))); err == nil {
		t.Fatal("ValidateColorLUT(10x10) succeeded")
	}
	strip16 := postfx.IdentityStripLUT(16) // 256x16
	if layout, n, err := postfx.ValidateColorLUT(strip16); err != nil || layout != postfx.ColorLUTStrip || n != 16 {
		t.Fatalf("ValidateColorLUT(256x16) = (%v, %d, %v)", layout, n, err)
	}
	hald4 := postfx.IdentityHaldLUT(4) // 64x64 (N=16)
	if layout, n, err := postfx.ValidateColorLUT(hald4); err != nil || layout != postfx.ColorLUTHald || n != 16 {
		t.Fatalf("ValidateColorLUT(64x64) = (%v, %d, %v)", layout, n, err)
	}
	hald8 := postfx.IdentityHaldLUT(8) // 512x512 (N=64)
	if layout, n, err := postfx.ValidateColorLUT(hald8); err != nil || layout != postfx.ColorLUTHald || n != 64 {
		t.Fatalf("ValidateColorLUT(512x512) = (%v, %d, %v)", layout, n, err)
	}

	frame := makeRichScene(24, 16)

	// Identity 2D strip LUT & identity Hald CLUT match input within 1 LSB.
	for name, lutImg := range map[string]*image.RGBA{
		"strip-256x16": strip16,
		"hald-64x64":   hald4,
		"hald-512x512": hald8,
	} {
		t.Run("identity-"+name, func(t *testing.T) {
			chain := postfx.MustCompile(postfx.ColorLUTEffect(core.ImageSource{Pixels: lutImg, Version: 1}))
			got, err := chain.Reference(frame, 24, 16, []core.Uniforms{{"Intensity": 1.0}})
			if err != nil {
				t.Fatal(err)
			}
			assertImageNear(t, name+" identity", got, frame, 1)
		})
	}

	// Build a channel-swapping (R <-> B) LUT in BOTH Strip and Hald formats.
	swapRGB := func(img *image.RGBA) *image.RGBA {
		out := image.NewRGBA(img.Rect)
		for y := range img.Rect.Dy() {
			for x := range img.Rect.Dx() {
				c := img.RGBAAt(x, y)
				out.SetRGBA(x, y, color.RGBA{R: c.B, G: c.G, B: c.R, A: 255})
			}
		}
		return out
	}
	swapStrip := swapRGB(strip16)
	swapHald := swapRGB(hald4)

	probeFrame := image.NewRGBA(image.Rect(0, 0, 8, 4))
	probeFrame.SetRGBA(0, 0, color.RGBA{220, 100, 30, 255})
	probeFrame.SetRGBA(1, 0, color.RGBA{110, 50, 15, 128}) // translucent
	probeFrame.SetRGBA(2, 0, color.RGBA{0, 0, 0, 0})       // transparent
	probeFrame.SetRGBA(3, 0, color.RGBA{37, 173, 211, 255})
	for y := 1; y < 4; y++ {
		for x := range 8 {
			probeFrame.SetRGBA(x, y, color.RGBA{uint8(x * 32), uint8(y * 70), uint8(255 - x*28), 255})
		}
	}

	stripPipe := postfx.MustCompilePipeline(postfx.ColorLUTEffect(core.ImageSource{Pixels: swapStrip, Version: 1}))
	defer stripPipe.Dispose()
	haldPipe := postfx.MustCompilePipeline(postfx.ColorLUTEffect(core.ImageSource{Pixels: swapHald, Version: 2}))
	defer haldPipe.Dispose()

	fullU := []core.Uniforms{{"Intensity": 1.0}}
	halfU := []core.Uniforms{{"Intensity": 0.5}}
	stripRef, err := stripPipe.Reference(probeFrame, 8, 4, fullU)
	if err != nil {
		t.Fatal(err)
	}
	haldRef, err := haldPipe.Reference(probeFrame, 8, 4, fullU)
	if err != nil {
		t.Fatal(err)
	}
	// Strip and Hald swap LUTs must agree within 1 LSB AND swap R<->B on pixel (0,0).
	assertImageNear(t, "swap Strip vs Hald", stripRef, haldRef, 1)
	if px := stripRef.RGBAAt(0, 0); !(math.Abs(float64(px.R)-30) <= 2) || !(math.Abs(float64(px.G)-100) <= 2) || !(math.Abs(float64(px.B)-220) <= 2) {
		t.Fatalf("swap LUT pixel (0,0) = %v, want ~(30, 100, 220, 255)", px)
	}
	// Half intensity blends halfway between original R=220 and swapped R=30 -> ~125.
	halfRef, err := stripPipe.Reference(probeFrame, 8, 4, halfU)
	if err != nil {
		t.Fatal(err)
	}
	if px := halfRef.RGBAAt(0, 0); !(math.Abs(float64(px.R)-125) <= 2) {
		t.Fatalf("half-intensity LUT pixel (0,0) = %v, want R~125", px)
	}
	// Invalid/nil LUT dimensions safely return input unchanged.
	badLUT := image.NewRGBA(image.Rect(0, 0, 13, 7))
	badChain := postfx.MustCompile(postfx.ColorLUTEffect(core.ImageSource{Pixels: badLUT, Version: 1}))
	badGot, err := badChain.Reference(probeFrame, 8, 4, fullU)
	if err != nil || !slices.Equal(badGot.Pix, probeFrame.Pix) {
		t.Fatalf("invalid LUT err=%v, changed pixels=%v", err, badGot != nil && !slices.Equal(badGot.Pix, probeFrame.Pix))
	}
	nilChain := postfx.MustCompile(postfx.ColorLUTEffect(core.ImageSource{}))
	nilGot, err := nilChain.Reference(probeFrame, 8, 4, fullU)
	if err != nil || !slices.Equal(nilGot.Pix, probeFrame.Pix) {
		t.Fatalf("empty LUT err=%v, changed pixels=%v", err, nilGot != nil && !slices.Equal(nilGot.Pix, probeFrame.Pix))
	}

	if hasShaderCompiler && supportsWindowlessCanvasShaders(t) {
		gpuStrip := renderPipelineGPU(t, stripPipe, probeFrame, 8, 4, fullU, nil)
		assertImageNear(t, "ColorLUT Strip GPU vs Reference", gpuStrip, stripRef, 1)

		gpuHald := renderPipelineGPU(t, haldPipe, probeFrame, 8, 4, fullU, nil)
		assertImageNear(t, "ColorLUT Hald GPU vs Reference", gpuHald, haldRef, 1)
	}
}

// --- 6. Active DistortionEffect (all 4 DistortKind modes) ---

func TestDistortionEffectAllFourModesAndSafety(t *testing.T) {
	const w, h = 40, 32
	// Structured scene: top half red-orange horizontal gradient, bottom half deep blue,
	// with a crisp vertical white stripe at x=20..22 so every distortion mode is obvious.
	frame := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			if y < h/2 {
				frame.SetRGBA(x, y, color.RGBA{R: uint8(160 + x*2), G: uint8(40 + y*4), B: 30, A: 255})
			} else {
				frame.SetRGBA(x, y, color.RGBA{R: 20, G: uint8(40 + (y-h/2)*4), B: uint8(140 + x*2), A: 255})
			}
		}
	}
	draw.Draw(frame, image.Rect(19, 0, 22, h), image.NewUniform(color.RGBA{255, 255, 255, 255}), image.Point{}, draw.Src)

	// Build a tangent-space normal map tilted strongly +X (R=255, G=128, B=255 -> nxy=(+1, 0)).
	tiltedNormal := image.NewRGBA(image.Rect(0, 0, 16, 16))
	draw.Draw(tiltedNormal, tiltedNormal.Rect, image.NewUniform(color.RGBA{255, 128, 255, 255}), image.Point{}, draw.Src)
	neutralNormal := image.NewRGBA(image.Rect(0, 0, 16, 16))
	draw.Draw(neutralNormal, neutralNormal.Rect, image.NewUniform(color.RGBA{128, 128, 255, 255}), image.Point{}, draw.Src)

	// Empty & nil Distortion -> exact identity.
	emptyD := postfx.NewDistortion(4)
	emptyChain := postfx.MustCompile(postfx.DistortionEffect(emptyD))
	if got, err := emptyChain.Reference(frame, w, h, []core.Uniforms{emptyD.Uniforms(1.0)}); err != nil || !slices.Equal(got.Pix, frame.Pix) {
		t.Fatalf("empty distortion err=%v, equal=%v", err, got != nil && slices.Equal(got.Pix, frame.Pix))
	}
	nilChain := postfx.MustCompile(postfx.DistortionEffect(nil))
	if got, err := nilChain.Reference(frame, w, h, nil); err != nil || !slices.Equal(got.Pix, frame.Pix) {
		t.Fatalf("nil distortion err=%v, equal=%v", err, got != nil && slices.Equal(got.Pix, frame.Pix))
	}

	cases := []struct {
		name    string
		regions []postfx.DistortRegion
		timeSec float64
		check   func(t *testing.T, got *image.RGBA)
	}{
		{
			name: "ring-shockwave",
			regions: []postfx.DistortRegion{{
				Kind:     postfx.DistortRing,
				Center:   core.Point{X: 20, Y: 16},
				Radius:   8,
				Width:    4,
				Strength: 5,
			}},
			check: func(t *testing.T, got *image.RGBA) {
				// Center (20, 16) is inside ring hole (dist=0, ringDist=8 >= 4) -> untouched white.
				if got.RGBAAt(20, 16) != frame.RGBAAt(20, 16) {
					t.Fatalf("ring center modified: %v", got.RGBAAt(20, 16))
				}
				// Far corner (1, 1) untouched.
				if got.RGBAAt(1, 1) != frame.RGBAAt(1, 1) {
					t.Fatalf("ring exterior modified: %v", got.RGBAAt(1, 1))
				}
				// On the ring perimeter (20, 8): white stripe shifts vertically, or (28, 16) shifts horizontally.
				if slices.Equal(got.Pix, frame.Pix) {
					t.Fatal("DistortRing did not distort any pixel")
				}
			},
		},
		{
			name: "noise-heat-haze",
			regions: []postfx.DistortRegion{{
				Kind:     postfx.DistortNoise,
				Center:   core.Point{X: 20, Y: 16},
				Radius:   12,
				Width:    8,
				Strength: 4,
			}},
			timeSec: 1.25,
			check: func(t *testing.T, got *image.RGBA) {
				if got.RGBAAt(1, 1) != frame.RGBAAt(1, 1) {
					t.Fatalf("noise exterior modified: %v", got.RGBAAt(1, 1))
				}
				if slices.Equal(got.Pix, frame.Pix) {
					t.Fatal("DistortNoise did not distort any pixel")
				}
			},
		},
		{
			name: "normal-refraction",
			regions: []postfx.DistortRegion{{
				Kind:     postfx.DistortNormal,
				Center:   core.Point{X: 16, Y: 16},
				Radius:   10,
				Strength: 6,
				Texture:  core.ImageSource{Pixels: tiltedNormal, Version: 1},
			}},
			check: func(t *testing.T, got *image.RGBA) {
				// At (16, 16), tilted normal shifts +6px right -> samples x=22 (just past/on white stripe) or x=20 at (14,16).
				if got.RGBAAt(15, 16) != (color.RGBA{255, 255, 255, 255}) {
					t.Fatalf("DistortNormal at (15,16) = %v, want refracted white stripe from x~20", got.RGBAAt(15, 16))
				}
				if got.RGBAAt(1, 1) != frame.RGBAAt(1, 1) {
					t.Fatalf("normal exterior modified: %v", got.RGBAAt(1, 1))
				}
			},
		},
		{
			name: "mirror-water-reflection",
			regions: []postfx.DistortRegion{{
				Kind:     postfx.DistortMirror,
				Center:   core.Point{X: 20, Y: 16},
				Radius:   0, // full width
				Width:    14,
				Strength: 0, // pure crisp reflection
				Flip:     false,
			}},
			check: func(t *testing.T, got *image.RGBA) {
				// Above waterline y=10 is untouched red-orange.
				if got.RGBAAt(5, 10) != frame.RGBAAt(5, 10) {
					t.Fatalf("above waterline modified: %v", got.RGBAAt(5, 10))
				}
				// Below waterline y=20 reflects y = 2*16 - 20.5 = 11.5 (row 11, red-orange sky!).
				refPx := got.RGBAAt(5, 20)
				if !(refPx.R > 150 && refPx.B < 60) {
					t.Fatalf("water reflection pixel (5,20) = %v, want reflected red-orange sky", refPx)
				}
			},
		},
		{
			name: "mirror-horizontal-flip",
			regions: []postfx.DistortRegion{{
				Kind:     postfx.DistortMirror,
				Center:   core.Point{X: 22, Y: 16},
				Radius:   12,
				Width:    10,
				Strength: 0,
				Flip:     true,
			}},
			check: func(t *testing.T, got *image.RGBA) {
				// At x=23 (1px right of mirror axis x=22), reflects x=20 (the white stripe!).
				if got.RGBAAt(23, 16) != (color.RGBA{255, 255, 255, 255}) {
					t.Fatalf("horizontal mirror at (23,16) = %v, want reflected white stripe", got.RGBAAt(23, 16))
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := postfx.NewDistortion(postfx.MaxDistortionRegions)
			d.Set(tc.regions)
			pipe := postfx.MustCompilePipeline(postfx.DistortionEffect(d))
			defer pipe.Dispose()
			u := []core.Uniforms{d.Uniforms(tc.timeSec)}
			ref, err := pipe.Reference(frame, w, h, u)
			if err != nil {
				t.Fatal(err)
			}
			tc.check(t, ref)

			if hasShaderCompiler && supportsWindowlessCanvasShaders(t) {
				gpu := renderPipelineGPU(t, pipe, frame, w, h, u, nil)
				// Allow 2 LSB tolerance (nearest sampling near sharp stripe boundaries can differ by 1px on fractional coords).
				assertImageNear(t, "Distortion/"+tc.name+" GPU vs Reference", gpu, ref, 2)
			}
		})
	}

	// Out-of-bounds UV clamping + NaN/Inf safety: huge strength must stay opaque (never read transparent outside frame).
	extremeD := postfx.NewDistortion(4)
	extremeD.Set([]postfx.DistortRegion{
		{Kind: postfx.DistortRing, Center: core.Point{X: 20, Y: 16}, Radius: 6, Width: 6, Strength: 500},
		{Kind: postfx.DistortNoise, Center: core.Point{X: core.Points(math.NaN()), Y: 10}, Radius: float32(math.Inf(1)), Strength: float32(math.NaN())},
		{Kind: postfx.DistortNormal, Center: core.Point{X: 10, Y: 10}, Radius: 8, Strength: 5, Texture: core.ImageSource{Pixels: neutralNormal, Version: 2}},
	})
	extremeChain := postfx.MustCompile(postfx.DistortionEffect(extremeD))
	gotExtreme, err := extremeChain.Reference(frame, w, h, []core.Uniforms{extremeD.Uniforms(math.NaN())})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < len(gotExtreme.Pix); i += 4 {
		if gotExtreme.Pix[i+3] != 255 {
			t.Fatalf("pixel %d alpha=%d under extreme distortion, want 255 (clamped UV)", i/4, gotExtreme.Pix[i+3])
		}
	}
}

// --- 7. Cross-backend shader translation for all new built-in effects ---

func TestNewBuiltinShadersTranslateToAllBackends(t *testing.T) {
	if !hasShaderCompiler {
		t.Skip("shaders unavailable under nsgo_noshader")
	}
	cases := []struct {
		name string
		eff  postfx.Effect
	}{
		{"blur", postfx.BlurEffect()},
		{"kawase-down", postfx.KawaseDownEffect()},
		{"kawase-up", postfx.KawaseUpEffect()},
		{"bloom-extract", postfx.BloomExtractEffect()},
		{"bloom-upsample", postfx.BloomUpsampleEffect()},
		{"bloom-composite", postfx.BloomCompositeEffect()},
		{"color-matrix", postfx.ColorMatrixEffect()},
		{"color-lut", postfx.ColorLUTEffect(core.ImageSource{})},
		{"distortion", postfx.DistortionEffect(nil)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			chain := postfx.MustCompile(tc.eff)
			sources, err := nsgotest.TranslateShader(chain.Program())
			if err != nil {
				t.Fatalf("TranslateShader(%s): %v", tc.name, err)
			}
			if sources.MSL == "" || sources.HLSL == "" || sources.GLSL == "" || sources.GLES == "" {
				t.Errorf("%s produced empty backend output: msl=%d hlsl=%d glsl=%d gles=%d",
					tc.name, len(sources.MSL), len(sources.HLSL), len(sources.GLSL), len(sources.GLES))
			}
		})
	}
}

// --- 8. Review regression tests ---

func TestMultiPassChainProgramNilAndEffectImagesAndResizeSlotReuse(t *testing.T) {
	// Single-stage ResolutionScale < 1 is MultiPass and must have Program() == nil.
	scaled := postfx.FlashEffect()
	scaled.ResolutionScale = 0.5
	cScaled := postfx.MustCompile(scaled)
	if !cScaled.MultiPass() {
		t.Fatal("ResolutionScale=0.5 chain should report MultiPass() == true")
	}
	if cScaled.Program() != nil {
		t.Fatalf("MultiPass single-stage scaled chain Program() = %v, want nil", cScaled.Program())
	}

	// Multi-pass chain with textured effects in separate stages: EffectImages must keep both in order.
	lutA := core.ImageSource{Pixels: postfx.IdentityStripLUT(4), Version: 11}
	lutB := core.ImageSource{Pixels: postfx.IdentityHaldLUT(2), Version: 22}
	e0 := postfx.ColorLUTEffect(lutA)
	e1 := postfx.ColorLUTEffect(lutB)
	e1.Barrier = true
	multiTex := postfx.MustCompile(e0, e1)
	if !multiTex.MultiPass() || multiTex.PassCount() != 2 {
		t.Fatalf("multiTex MultiPass=%v PassCount=%d, want true / 2", multiTex.MultiPass(), multiTex.PassCount())
	}
	effImgs := multiTex.EffectImages(nil)
	if len(effImgs) != 2 || effImgs[0].Version != 11 || effImgs[1].Version != 22 {
		t.Fatalf("EffectImages(nil) = %+v, want [v11, v22]", effImgs)
	}
	frame := makeRichScene(16, 12)
	frameSrc := core.ImageSource{Pixels: frame, Version: 1}
	allImgs := multiTex.Images(frameSrc, nil)
	if len(allImgs) != 3 || allImgs[0].Version != 1 || allImgs[1].Version != 11 || allImgs[2].Version != 22 {
		t.Fatalf("Images(frame, nil) = %+v, want [v1, v11, v22]", allImgs)
	}

	// Resize reuses the exact same OffscreenCanvas slot ID (no offscreenCache ID leak) while bumping Version & ResizeCount.
	pipe := postfx.NewPipeline(multiTex)
	defer pipe.Dispose()
	u := []core.Uniforms{{"Intensity": 1.0}, {"Intensity": 1.0}}
	if hasShaderCompiler {
		// The frame grows with the view, as a game's frame does. Drawing the 16x12 frame over 24x18 instead puts the centers of every third row and column exactly on a frame texel edge (1.5 / 18 * 12 = 1.0), where the texel a GPU reads depends on the last bit of its float32 arithmetic, which neither GLSL (division may be 2.5 ULP off) nor the shader compilers pin down: Linux's OpenGL reads the row above there, while Reference and Metal read the row below, one gradient step (20) apart.
		frame24 := makeRichScene(24, 18)
		frame24Src := core.ImageSource{Pixels: frame24, Version: 2}
		d1 := &core.Drawing{}
		pipe.Draw(d1, frameSrc, core.Bounds{Size: core.Size{Width: 16, Height: 12}}, u, nil)
		d2 := &core.Drawing{}
		pipe.Draw(d2, frame24Src, core.Bounds{Size: core.Size{Width: 24, Height: 18}}, u, nil)
		if pipe.ResizeCount() != 1 {
			t.Fatalf("ResizeCount = %d, want 1", pipe.ResizeCount())
		}
		if !d1.Shaded() || !d2.Shaded() {
			t.Fatal("expected shaded drawings before and after resize")
		}
		// Verify GPU parity after resize too!
		ref24, err := pipe.Reference(frame24, 24, 18, u)
		if err != nil {
			t.Fatal(err)
		}
		if supportsWindowlessCanvasShaders(t) {
			gpu24 := renderPipelineGPU(t, pipe, frame24, 24, 18, u, nil)
			assertImageNear(t, "multi-tex resized GPU vs Reference", gpu24, ref24, 2)
		}
	}

	// Excess uniforms / textures panic consistently with Chain.Uniforms / Chain.EffectImages.
	for name, fn := range map[string]func(){
		"excess-uniforms": func() {
			pipe.Draw(&core.Drawing{}, frameSrc, core.Bounds{Size: core.Size{Width: 16, Height: 12}}, make([]core.Uniforms, 3), nil)
		},
		"excess-textures": func() {
			pipe.Draw(&core.Drawing{}, frameSrc, core.Bounds{Size: core.Size{Width: 16, Height: 12}}, nil, make([]core.ImageSource, 3))
		},
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatalf("%s did not panic", name)
				}
			}()
			fn()
		})
	}
}

func TestInteriorUnboundAuxTextureMatchesCPUAndGPU(t *testing.T) {
	// Fused stage with an interior unbound textured effect (PaletteRamp with zero ImageSource)
	// before a bound textured effect (ColorLUTEffect with a swap LUT).
	strip := postfx.IdentityStripLUT(8)
	swapStrip := image.NewRGBA(strip.Rect)
	for y := range strip.Rect.Dy() {
		for x := range strip.Rect.Dx() {
			c := strip.RGBAAt(x, y)
			swapStrip.SetRGBA(x, y, color.RGBA{R: c.B, G: c.G, B: c.R, A: 255})
		}
	}
	pipe := postfx.MustCompilePipeline(
		postfx.PaletteRamp(core.ImageSource{}),
		postfx.ColorLUTEffect(core.ImageSource{Pixels: swapStrip, Version: 1}),
	)
	defer pipe.Dispose()

	frame := makeRichScene(16, 12)
	u := []core.Uniforms{{"Amount": 1.0, "Row": 0.0}, {"Intensity": 1.0}}
	ref, err := pipe.Reference(frame, 16, 12, u)
	if err != nil {
		t.Fatal(err)
	}
	// Ensure frame was NOT erased to transparent black and R<->B swap actually applied.
	if ref.RGBAAt(4, 4).A != 255 {
		t.Fatalf("interior unbound PaletteRamp corrupted alpha: %v", ref.RGBAAt(4, 4))
	}
	if hasShaderCompiler && supportsWindowlessCanvasShaders(t) {
		gpu := renderPipelineGPU(t, pipe, frame, 16, 12, u, nil)
		assertImageNear(t, "interior-unbound PaletteRamp + ColorLUT GPU vs Reference", gpu, ref, 1)
	}
}

func TestBlurGaussianResolutionScaleIsotropicAndHugeDirection(t *testing.T) {
	const w, h = 48, 48
	frame := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(frame, frame.Rect, image.NewUniform(color.RGBA{10, 10, 10, 255}), image.Point{}, draw.Src)
	draw.Draw(frame, image.Rect(20, 20, 28, 28), image.NewUniform(color.RGBA{255, 255, 255, 255}), image.Point{}, draw.Src)

	p, u, err := postfx.NewBlurPipeline(postfx.BlurConfig{
		Mode:            postfx.BlurGaussian,
		Radius:          6,
		Passes:          1,
		ResolutionScale: 0.5,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Dispose()
	got, err := p.Reference(frame, w, h, u)
	if err != nil {
		t.Fatal(err)
	}
	// Horizontal and vertical reach around the symmetric centered square [20..27]x[20..27]
	// (symmetric pairs 23-dist / 24+dist cancel half-pixel 2x grid quantization).
	for _, dist := range []int{2, 5, 8} {
		hPx := 0.5 * (luma(got.RGBAAt(23-dist, 24)) + luma(got.RGBAAt(24+dist, 24)))
		vPx := 0.5 * (luma(got.RGBAAt(24, 23-dist)) + luma(got.RGBAAt(24, 24+dist)))
		if !(math.Abs(hPx-vPx) <= 4.0) {
			t.Fatalf("anisotropic Gaussian blur at ResolutionScale=0.5 dist=%d: horiz=%.1f vert=%.1f", dist, hPx, vPx)
		}
	}

	// Huge Direction vector {1e25, 1e25} must not overflow float32 sqrt on GPU and must match CPU Reference.
	single := postfx.MustCompilePipeline(postfx.BlurEffect())
	defer single.Dispose()
	hugeU := []core.Uniforms{{"Radius": float32(3), "Direction": []float32{1e25, 1e25}}}
	refHuge, err := single.Reference(frame, w, h, hugeU)
	if err != nil {
		t.Fatal(err)
	}
	if hasShaderCompiler && supportsWindowlessCanvasShaders(t) {
		gpuHuge := renderPipelineGPU(t, single, frame, w, h, hugeU, nil)
		assertImageNear(t, "Blur huge Direction GPU vs Reference", gpuHuge, refHuge, 2)
	}
}

func TestBloomDefaultConfigSharpDotAndMipEdgesAndShortCircuit(t *testing.T) {
	// 1-2px sharp bright dot under DefaultBloomConfig() (Radius: 1.0) must match GPU vs CPU tightly.
	const w, h = 48, 32
	dotFrame := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dotFrame, dotFrame.Rect, image.NewUniform(color.RGBA{8, 12, 20, 255}), image.Point{}, draw.Src)
	draw.Draw(dotFrame, image.Rect(23, 15, 25, 17), image.NewUniform(color.RGBA{255, 255, 255, 255}), image.Point{}, draw.Src)

	defCfg := postfx.DefaultBloomConfig()
	bp := postfx.MustNewBloomPipeline(defCfg)
	defer bp.Dispose()

	refDot, err := bp.Reference(dotFrame, w, h)
	if err != nil {
		t.Fatal(err)
	}
	if hasShaderCompiler && supportsWindowlessCanvasShaders(t) {
		gpuDot := renderBloomGPU(t, bp, dotFrame, w, h)
		assertImageNear(t, "DefaultBloomConfig 2px dot GPU vs Reference", gpuDot, refDot, 2)
	}

	// Intensity == 0 short-circuits Draw without scheduling any shader passes.
	zeroCfg := defCfg
	zeroCfg.Intensity = 0
	bp.SetConfig(zeroCfg)
	dOff := &core.Drawing{}
	size := core.Size{Width: w, Height: h}
	bp.Draw(dOff, core.ImageSource{Pixels: dotFrame, Size: size, Version: 1}, core.Bounds{Size: size})
	if dOff.Shaded() {
		t.Fatal("BloomPipeline.Draw with Intensity=0 scheduled shader passes instead of short-circuiting")
	}
	if len(dOff.Ops) == 0 {
		t.Fatal("BloomPipeline.Draw with Intensity=0 recorded no draw op")
	}

	// MipLevels 1 and 6 compile, render, resize, and dispose cleanly.
	for _, levels := range []int{1, 6} {
		c := defCfg
		c.MipLevels = levels
		p := postfx.MustNewBloomPipeline(c)
		if p.Config().MipLevels != levels {
			t.Fatalf("MipLevels=%d got %d", levels, p.Config().MipLevels)
		}
		if _, err := p.Reference(dotFrame, w, h); err != nil {
			t.Fatalf("MipLevels=%d Reference: %v", levels, err)
		}
		if hasShaderCompiler {
			d1 := &core.Drawing{}
			p.Draw(d1, core.ImageSource{Pixels: dotFrame, Size: size, Version: 1}, core.Bounds{Size: size})
			d2 := &core.Drawing{}
			p.Draw(d2, core.ImageSource{Pixels: dotFrame, Size: size, Version: 1}, core.Bounds{Size: core.Size{Width: 64, Height: 48}})
			if p.Pipeline().ResizeCount() != 1 {
				t.Fatalf("MipLevels=%d ResizeCount = %d, want 1", levels, p.Pipeline().ResizeCount())
			}
		}
		p.Dispose()
		p.Dispose()
		if !p.Disposed() {
			t.Fatalf("MipLevels=%d not Disposed after Dispose()", levels)
		}
	}
}

func TestColorMatrixNaNInfActiveAmountAndRawUniforms(t *testing.T) {
	frame := makeRichScene(8, 6)
	chain := postfx.MustCompile(postfx.ColorMatrixEffect())
	pipe := postfx.NewPipeline(chain)
	defer pipe.Dispose()

	// Matrix with NaN/Inf entries applied at Amount=1.0 via Uniforms() and via raw core.Uniforms.
	rawU := []core.Uniforms{{
		"Row0":   []float32{float32(math.NaN()), 0, 0, 0},
		"Row1":   []float32{0, 1, 0, 0},
		"Row2":   []float32{0, 0, float32(math.Inf(1)), 0},
		"Row3":   []float32{0, 0, 0, 1},
		"Offset": []float32{float32(math.Inf(-1)), 0, 0, 0},
		"Amount": float32(1.0),
	}}
	ref, err := chain.Reference(frame, 8, 6, rawU)
	if err != nil {
		t.Fatal(err)
	}
	// Row0/Row2 sanitized to 0, Row1 kept green, Row3 kept alpha.
	if px := ref.RGBAAt(4, 3); px.R != 0 || px.B != 0 || px.G != frame.RGBAAt(4, 3).G || px.A != frame.RGBAAt(4, 3).A {
		t.Fatalf("raw NaN/Inf ColorMatrix at (4,3) = %v, want (0, %d, 0, %d)", px, frame.RGBAAt(4, 3).G, frame.RGBAAt(4, 3).A)
	}
	if hasShaderCompiler && supportsWindowlessCanvasShaders(t) {
		gpu := renderPipelineGPU(t, pipe, frame, 8, 6, rawU, nil)
		assertImageNear(t, "ColorMatrix raw NaN/Inf Amount=1 GPU vs Reference", gpu, ref, 1)
	}
}

func TestColorLUTNonPowerOfTwoHaldAndValidationBoundaries(t *testing.T) {
	// Boundary validation cases.
	for name, dims := range map[string][2]int{
		"0x0":   {0, 0},
		"1x1":   {1, 1},
		"16x16": {16, 16},
		"16x4":  {16, 4}, // valid 4-cube strip!
	} {
		img := image.NewRGBA(image.Rect(0, 0, dims[0], dims[1]))
		layout, n, err := postfx.ValidateColorLUT(img)
		if name == "16x4" {
			if err != nil || layout != postfx.ColorLUTStrip || n != 4 {
				t.Fatalf("ValidateColorLUT(16x4) = (%v, %d, %v), want Strip/4/nil", layout, n, err)
			}
		} else if err == nil {
			t.Fatalf("ValidateColorLUT(%s) succeeded (%v, %d), want error", name, layout, n)
		}
	}

	// Non-power-of-two Hald CLUT level 3 (27x27, cube N=9) must match identity within 2 LSB on BOTH CPU and GPU
	// (guards against GPU fast-math floor(g/3) under-rounding into out-of-bounds tx >= 27).
	hald3 := postfx.IdentityHaldLUT(3)
	if layout, n, err := postfx.ValidateColorLUT(hald3); err != nil || layout != postfx.ColorLUTHald || n != 9 {
		t.Fatalf("ValidateColorLUT(27x27) = (%v, %d, %v), want Hald/9/nil", layout, n, err)
	}
	frame := makeRichScene(24, 16)
	pipe := postfx.MustCompilePipeline(postfx.ColorLUTEffect(core.ImageSource{Pixels: hald3, Version: 1}))
	defer pipe.Dispose()
	u := []core.Uniforms{{"Intensity": 1.0}}
	ref, err := pipe.Reference(frame, 24, 16, u)
	if err != nil {
		t.Fatal(err)
	}
	assertImageNear(t, "Hald3 identity CPU vs frame", ref, frame, 2)
	if hasShaderCompiler && supportsWindowlessCanvasShaders(t) {
		gpu := renderPipelineGPU(t, pipe, frame, 24, 16, u, nil)
		assertImageNear(t, "Hald3 identity GPU vs Reference", gpu, ref, 1)
	}
}

func TestDistortionCapFallbackMirrorWaveAndRingEdgeCases(t *testing.T) {
	// Cap > MaxDistortionRegions (20 regions): Uniforms, Texture, and MaxSampleOffset all cap at 16.
	d := postfx.NewDistortion(20)
	regions := make([]postfx.DistortRegion, 20)
	for i := range 20 {
		regions[i] = postfx.DistortRegion{
			Kind:     postfx.DistortRing,
			Center:   core.Point{X: 10, Y: 10},
			Radius:   4,
			Width:    2,
			Strength: 2,
		}
	}
	// Put a huge strength and normal texture ONLY past MaxDistortionRegions (index 18): must be ignored!
	regions[18] = postfx.DistortRegion{
		Kind:     postfx.DistortNormal,
		Strength: 999,
		Texture:  core.ImageSource{Pixels: image.NewRGBA(image.Rect(0, 0, 4, 4)), Version: 99},
	}
	d.Set(regions)
	if got := postfx.Float(d.Uniforms(0), "RegionCount"); got != postfx.MaxDistortionRegions {
		t.Fatalf("RegionCount = %v, want %d", got, postfx.MaxDistortionRegions)
	}
	if d.Texture().Version != 0 {
		t.Fatalf("Texture() picked region past MaxDistortionRegions: %+v", d.Texture())
	}
	if d.MaxSampleOffset() != 2 {
		t.Fatalf("MaxSampleOffset() = %v, want 2 (ignoring index 18)", d.MaxSampleOffset())
	}

	// DistortMirror MaxSampleOffset includes 2*Width + |Strength|.
	dm := postfx.NewDistortion(2)
	dm.Set([]postfx.DistortRegion{{
		Kind:     postfx.DistortMirror,
		Center:   core.Point{X: 16, Y: 16},
		Width:    12,
		Strength: 3,
	}})
	if got := dm.MaxSampleOffset(); got != 27 {
		t.Fatalf("DistortMirror MaxSampleOffset() = %v, want 27 (2*12 + 3)", got)
	}

	// Exercise: DistortNormal nil-texture analytical fallback, DistortMirror wave Strength > 0,
	// DistortRing Flip=true and zero Width/Radius edge cases.
	frame := makeRichScene(32, 24)
	cases := []struct {
		name      string
		r         postfx.DistortRegion
		wantDelta bool
	}{
		{"normal-nil-tex", postfx.DistortRegion{Kind: postfx.DistortNormal, Center: core.Point{X: 16, Y: 12}, Radius: 8, Strength: 5}, true},
		{"mirror-wave", postfx.DistortRegion{Kind: postfx.DistortMirror, Center: core.Point{X: 16, Y: 12}, Width: 10, Strength: 3}, true},
		{"ring-flip", postfx.DistortRegion{Kind: postfx.DistortRing, Center: core.Point{X: 16, Y: 12}, Radius: 6, Width: 0, Strength: 4, Flip: true}, true},
		{"ring-zero-radius", postfx.DistortRegion{Kind: postfx.DistortRing, Center: core.Point{X: 16, Y: 12}, Radius: 0, Width: 4, Strength: 5}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dd := postfx.NewDistortion(1)
			dd.Set([]postfx.DistortRegion{tc.r})
			pipe := postfx.MustCompilePipeline(postfx.DistortionEffect(dd))
			defer pipe.Dispose()
			u := []core.Uniforms{dd.Uniforms(0.75)}
			ref, err := pipe.Reference(frame, 32, 24, u)
			if err != nil {
				t.Fatal(err)
			}
			changed := !slices.Equal(ref.Pix, frame.Pix)
			if changed != tc.wantDelta {
				t.Fatalf("%s changed=%v, want %v", tc.name, changed, tc.wantDelta)
			}
			if hasShaderCompiler && supportsWindowlessCanvasShaders(t) {
				gpu := renderPipelineGPU(t, pipe, frame, 32, 24, u, nil)
				assertImageNear(t, "DistortionEdge/"+tc.name+" GPU vs Reference", gpu, ref, 2)
			}
		})
	}
}
