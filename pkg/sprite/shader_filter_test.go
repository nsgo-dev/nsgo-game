package sprite_test

import (
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/postfx"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func makeSolidAtlas(w, h int, c color.RGBA) (*sprite.Atlas, *image.RGBA) {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, c)
		}
	}
	return &sprite.Atlas{
		Image: core.ImageSource{Pixels: img, Version: 1},
		Frames: map[string]sprite.Frame{
			"box": {Name: "box", X: 0, Y: 0, W: float32(w), H: float32(h), Width: float32(w), Height: float32(h)},
		},
	}, img
}

func makePaddedSpriteAtlas() (*sprite.Atlas, *image.RGBA) {
	// 16x16 frame with opaque 8x8 square in the center (4..11, 4..11) and transparent border.
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 4; y < 12; y++ {
		for x := 4; x < 12; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 220, G: 80, B: 40, A: 255})
		}
	}
	return &sprite.Atlas{
		Image: core.ImageSource{Pixels: img, Version: 1},
		Frames: map[string]sprite.Frame{
			"dot": {Name: "dot", X: 0, Y: 0, W: 16, H: 16, Width: 16, Height: 16},
		},
	}, img
}

// --- 1. Custom per-sprite & per-batch GPU shaders (Drawing.SetShader) ---

func TestCustomSpriteAndBatchShadersWithAuxTexturesAnimatedUniformsAndNoLeak(t *testing.T) {
	if !hasShaderCompiler {
		t.Skip("custom GPU shaders require shader compiler")
	}

	// Custom shader reading atlas as image0 and 3 auxiliary textures (image1..image3)
	// plus a Strength uniform that can be driven by an AnimatedValue.
	const auxShaderSrc = `package main

var Strength float

func Fragment(dst vec4, pos vec2) vec4 {
	base := image0At(dst.xy)
	if base.a <= 0.0 {
		return vec4(0.0)
	}
	t1 := image1At(vec2(0.5, 0.5))
	t2 := image2At(vec2(0.5, 0.5))
	t3 := image3At(vec2(0.5, 0.5))
	auxRGB := clamp(t1.rgb + t2.rgb + t3.rgb, vec3(0.0), vec3(1.0))
	k := clamp(Strength, 0.0, 1.0)
	rgb := mix(base.rgb, auxRGB*base.a, k)
	return vec4(rgb, base.a)
}
`
	prog, err := core.CompileShader(auxShaderSrc)
	if err != nil {
		t.Fatalf("CompileShader: %v", err)
	}

	makeTex := func(c color.RGBA) core.ImageSource {
		im := image.NewRGBA(image.Rect(0, 0, 2, 2))
		for y := range 2 {
			for x := range 2 {
				im.SetRGBA(x, y, c)
			}
		}
		return core.ImageSource{Pixels: im, Version: 1, Size: core.Size{Width: 2, Height: 2}}
	}
	texR := makeTex(color.RGBA{R: 20, G: 0, B: 0, A: 255})
	texG := makeTex(color.RGBA{R: 0, G: 200, B: 0, A: 255})
	texB := makeTex(color.RGBA{R: 0, G: 0, B: 240, A: 255})

	paintA := prog.Paint(core.Uniforms{"Strength": 1.0}, texR, texG, texB)
	paintB := prog.Paint(core.Uniforms{"Strength": 0.5}, texR, texG, texB)
	outerPaint := prog.Paint(core.Uniforms{"Strength": 0.25}, texR, texG, texB)

	atlas, _ := makeSolidAtlas(8, 8, color.RGBA{R: 240, G: 40, B: 20, A: 255})
	f := atlas.Frames["box"]

	t.Run("batch_shader_preserves_draw_atlas_and_never_leaks", func(t *testing.T) {
		s1 := sprite.NewSprite(f)
		s1.X, s1.Y = 2, 4
		s2 := sprite.NewSprite(f)
		s2.X, s2.Y = 14, 4
		s3 := sprite.NewSprite(f)
		s3.X, s3.Y = 26, 4

		counter := &sprite.DrawCounter{}
		batch := &sprite.Batch{
			Atlas:   atlas,
			Shader:  paintA,
			Stats:   counter,
			Sprites: []*sprite.Sprite{&s1, &s2, &s3},
		}

		var d core.Drawing
		batch.Draw(&d)
		// Follow batch.Draw with a plain draw to verify ClearShader prevented leakage.
		d.DrawImageFrom(atlas.Image, 0, 0, 8, 8, 38, 4, 8, 8)

		if counter.AtlasCalls != 1 || counter.AtlasSprites != 3 {
			t.Fatalf("Batch.Shader broke DrawAtlas batching: stats=%+v", counter)
		}
		var atlasOp, trailingImgOp core.DrawOp
		foundAtlas, foundTrailing := false, false
		for _, op := range d.Ops {
			if op.Kind == core.DrawAtlas {
				atlasOp = op
				foundAtlas = true
			}
			if op.Kind == core.DrawImage {
				trailingImgOp = op
				foundTrailing = true
			}
		}
		if !foundAtlas || atlasOp.Shader != paintA {
			t.Fatalf("DrawAtlas op missing expected Batch.Shader paintA")
		}
		if !foundTrailing || trailingImgOp.Shader != (core.ShaderPaint{}) {
			t.Fatalf("shader leaked onto trailing DrawImage op after Batch.Draw")
		}

		// Render on GPU and verify shaded sprites carry image1+image2+image3 (20,200,240)
		// while trailing unshaded sprite keeps original red (240,40,20).
		if canRenderCanvasShaders(t) {
			img := renderDrawing(t, 52, 16, &d)
			for _, x := range []int{6, 18, 30} {
				p := img.RGBAAt(x, 8)
				if p.R > 40 || p.G < 180 || p.B < 220 || p.A != 255 {
					t.Fatalf("shaded batch sprite at x=%d got %v, want ~(20,200,240,255)", x, p)
				}
			}
			pTrail := img.RGBAAt(42, 8)
			if pTrail.R < 220 || pTrail.G > 60 || pTrail.B > 40 || pTrail.A != 255 {
				t.Fatalf("trailing unshaded sprite got %v, want original ~(240,40,20,255)", pTrail)
			}
		}
	})

	t.Run("per_sprite_shader_batches_identical_splits_different_and_restores_caller_shader", func(t *testing.T) {
		a1 := sprite.NewSprite(f)
		a1.X, a1.Shader = 0, paintA
		a2 := sprite.NewSprite(f)
		a2.X, a2.Shader = 10, paintA
		b1 := sprite.NewSprite(f)
		b1.X, b1.Shader = 20, paintB
		b2 := sprite.NewSprite(f)
		b2.X, b2.Shader = 30, paintB
		plain1 := sprite.NewSprite(f)
		plain1.X = 40
		plain2 := sprite.NewSprite(f)
		plain2.X = 50

		counter := &sprite.DrawCounter{}
		batch := &sprite.Batch{
			Atlas:   atlas,
			Stats:   counter,
			Sprites: []*sprite.Sprite{&a1, &a2, &b1, &b2, &plain1, &plain2},
		}

		// Also verify caller-owned outer SetShader is preserved across Batch.Draw.
		var d core.Drawing
		d.SetShader(outerPaint)
		batch.Draw(&d)
		d.DrawImageFrom(atlas.Image, 0, 0, 8, 8, 60, 0, 8, 8)
		d.ClearShader()

		if counter.AtlasCalls != 3 || counter.AtlasSprites != 6 {
			t.Fatalf("stats = %+v, want 3 DrawAtlas runs (paintA, paintB, plain) of 6 sprites", counter)
		}
		if got := counter.Reasons[sprite.BreakShaderChange]; got != 2 {
			t.Fatalf("BreakShaderChange = %d, want 2", got)
		}

		var atlasShaders []core.ShaderPaint
		var afterShader core.ShaderPaint
		for _, op := range d.Ops {
			switch op.Kind {
			case core.DrawAtlas:
				atlasShaders = append(atlasShaders, op.Shader)
			case core.DrawImage:
				afterShader = op.Shader
			}
		}
		if len(atlasShaders) != 3 {
			t.Fatalf("got %d DrawAtlas ops, want 3", len(atlasShaders))
		}
		if atlasShaders[0] != paintA || atlasShaders[1] != paintB || atlasShaders[2] != outerPaint {
			t.Fatalf("atlas shader runs did not match expected paints")
		}
		if afterShader != outerPaint {
			t.Fatalf("caller's outer SetShader was not restored after Batch.Draw")
		}
	})

	t.Run("animated_uniform_binds_draw_slots", func(t *testing.T) {
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			pulse := core.NewAnimatedValue(cx, 0.75)
			animPaint := prog.Paint(core.Uniforms{"Strength": pulse}, texR, texG, texB)
			s1 := sprite.NewSprite(f)
			s1.X, s1.Shader = 4, animPaint
			s2 := sprite.NewSprite(f)
			s2.X, s2.Shader = 16, animPaint
			batch := &sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&s1, &s2}}
			return core.Canvas{
				TestID: "anim-shader",
				Style:  core.Style{Width: core.Pt(40), Height: core.Pt(20)},
				Draw: func(d *core.Drawing, _ core.Size) {
					batch.Draw(d)
				},
			}
		})
		gotD := app.Find("anim-shader").Drawing
		if !gotD.Shaded() {
			t.Fatal("animated sprite shader did not mark Drawing as shaded")
		}
		if len(gotD.Slots) == 0 {
			t.Fatal("animated uniform did not bind any DrawSlot on the shaded DrawAtlas op")
		}
	})
}

// --- 2. Sprite.Effect fallback (> MaxShaderPaletteEntries & Custom) + precedence ---

func TestEffectCPUFallbackOverPaletteLimitAndShaderPrecedence(t *testing.T) {
	atlas, _ := makeSolidAtlas(8, 8, color.RGBA{R: 100, G: 50, B: 20, A: 255})
	f := atlas.Frames["box"]

	// 9 palette entries exceeds MaxShaderPaletteEntries (8) -> automatic CPU fallback.
	entries := make([]sprite.PaletteEntry, sprite.MaxShaderPaletteEntries+1)
	for i := range sprite.MaxShaderPaletteEntries {
		entries[i] = sprite.PaletteEntry{From: core.RGB(uint32(i+1) << 16), To: core.RGB(0x111111)}
	}
	entries[sprite.MaxShaderPaletteEntries] = sprite.PaletteEntry{
		From: core.RGB(0x643214), // (100, 50, 20)
		To:   core.RGB(0x00ff88),
	}

	sp := sprite.NewSprite(f)
	sp.X, sp.Y = 2, 2
	sp.Effect = &sprite.Effect{PaletteSwap: sprite.PaletteSwap{Entries: entries}}

	batch := &sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&sp}}
	var d core.Drawing
	batch.Draw(&d)
	if d.Shaded() {
		t.Fatal("PaletteSwap with > MaxShaderPaletteEntries must fall back to CPU path without shader ops")
	}
	img := gametest.RenderOps(16, 16, &d)
	if p := img.RGBAAt(5, 5); p != (color.RGBA{R: 0x00, G: 0xff, B: 0x88, A: 255}) {
		t.Fatalf("9th palette entry CPU fallback pixel = %v, want (0,255,136,255)", p)
	}

	// Custom Sprite.Shader takes precedence over Sprite.Effect and Batch.ColorMatrix.
	if hasShaderCompiler {
		solidProg, err := core.CompileShader(`package main
func Fragment(dst vec4, pos vec2) vec4 {
	c := image0At(dst.xy)
	return vec4(0.0, 0.0, c.a, c.a)
}
`)
		if err != nil {
			t.Fatalf("CompileShader: %v", err)
		}
		customPaint := solidProg.Paint(nil)
		cm := sprite.Invert()
		sCustom := sprite.NewSprite(f)
		sCustom.X, sCustom.Y = 2, 2
		sCustom.Shader = customPaint
		sCustom.Effect = &sprite.Effect{Flash: sprite.Silhouette(core.RGB(0xff0000))}

		b := &sprite.Batch{Atlas: atlas, ColorMatrix: &cm, Sprites: []*sprite.Sprite{&sCustom}}
		d.Reset()
		b.Draw(&d)
		if canRenderCanvasShaders(t) {
			out := renderDrawing(t, 16, 16, &d)
			if p := out.RGBAAt(5, 5); p.R > 5 || p.G > 5 || p.B < 245 {
				t.Fatalf("Sprite.Shader precedence pixel = %v, want pure blue from Sprite.Shader", p)
			}
		}
	}
}

// --- 3. ColorMatrix wiring on Sprite and Batch (GPU + nsgo_noshader CPU fallback) ---

func TestColorMatrixOnSpriteAndBatchGPUAndCPUFallback(t *testing.T) {
	atlas, _ := makePaddedSpriteAtlas() // 16x16 frame, opaque (220,80,40) at 4..11, transparent outside
	f := atlas.Frames["dot"]

	t.Run("batch_colormatrix_batches_into_one_draw_atlas_and_keeps_transparent_clear", func(t *testing.T) {
		inv := sprite.Invert()
		s1 := sprite.NewSprite(f)
		s1.X, s1.Y = 0, 0
		s2 := sprite.NewSprite(f)
		s2.X, s2.Y = 20, 0

		counter := &sprite.DrawCounter{}
		batch := &sprite.Batch{
			Atlas:       atlas,
			ColorMatrix: &inv,
			Stats:       counter,
			Sprites:     []*sprite.Sprite{&s1, &s2},
		}
		var d core.Drawing
		batch.Draw(&d)
		// Trailing unshaded draw to confirm zero shader leak.
		d.DrawImageFrom(atlas.Image, 0, 0, 16, 16, 40, 0, 16, 16)

		if hasShaderCompiler {
			if !d.Shaded() {
				t.Fatal("expected Batch.ColorMatrix to use GPU shader when shaders are available")
			}
			if counter.AtlasCalls != 1 || counter.AtlasSprites != 2 {
				t.Fatalf("Batch.ColorMatrix broke DrawAtlas batching: stats=%+v", counter)
			}
		} else {
			if d.Shaded() {
				t.Fatal("nsgo_noshader Batch.ColorMatrix must not record shader ops")
			}
		}

		out := renderDrawing(t, 60, 16, &d)
		// Inverted (220,80,40) -> (35,175,215,255).
		for _, cx := range []int{8, 28} {
			p := out.RGBAAt(cx, 8)
			if absDiff(p.R, 35) > 2 || absDiff(p.G, 175) > 2 || absDiff(p.B, 215) > 2 || p.A != 255 {
				t.Fatalf("inverted batch sprite at x=%d got %v, want ~(35,175,215,255)", cx, p)
			}
		}
		// Transparent border pixel MUST remain strictly transparent (0,0,0,0) under Invert/Brightness!
		if p := out.RGBAAt(1, 1); p != (color.RGBA{}) {
			t.Fatalf("transparent margin pixel under Invert = %v, want (0,0,0,0)", p)
		}
		// Trailing unshaded sprite keeps original (220,80,40,255).
		pTrail := out.RGBAAt(48, 8)
		if absDiff(pTrail.R, 220) > 2 || absDiff(pTrail.G, 80) > 2 || absDiff(pTrail.B, 40) > 2 {
			t.Fatalf("trailing sprite after Batch.ColorMatrix got %v, want original (220,80,40)", pTrail)
		}
	})

	t.Run("sprite_and_batch_colormatrix_compose_and_sanitize_nonfinite", func(t *testing.T) {
		gray := sprite.Grayscale()
		bright := sprite.Brightness(0.2)
		s := sprite.NewSprite(f)
		s.X, s.Y = 0, 0
		s.ColorMatrix = &gray

		// Batch.ColorMatrix applies after Sprite.ColorMatrix.
		batch := &sprite.Batch{
			Atlas:       atlas,
			ColorMatrix: &bright,
			Sprites:     []*sprite.Sprite{&s},
		}
		var d core.Drawing
		batch.Draw(&d)
		out := renderDrawing(t, 16, 16, &d)

		// Expected: grayscale of (220/255, 80/255, 40/255) + 0.2.
		lum := 0.2126*(220.0/255.0) + 0.7152*(80.0/255.0) + 0.0722*(40.0/255.0) + 0.2
		want := uint8(math.Round(lum * 255))
		p := out.RGBAAt(8, 8)
		if absDiff(p.R, want) > 3 || absDiff(p.G, want) > 3 || absDiff(p.B, want) > 3 || p.A != 255 {
			t.Fatalf("composed Grayscale+Brightness pixel = %v, want gray ~%d", p, want)
		}
		if pTrans := out.RGBAAt(1, 1); pTrans != (color.RGBA{}) {
			t.Fatalf("transparent pixel under Brightness = %v, want transparent", pTrans)
		}

		// NaN/Inf matrix entries must sanitize safely without panic.
		bad := sprite.IdentityColorMatrix()
		bad[0] = float32(math.NaN())
		bad[4] = float32(math.Inf(1))
		s.ColorMatrix = &bad
		batch.ColorMatrix = nil
		d.Reset()
		batch.Draw(&d)
		_ = renderDrawing(t, 16, 16, &d)
	})

	t.Run("effect_composes_with_colormatrix", func(t *testing.T) {
		inv := sprite.Invert()
		s := sprite.NewSprite(f)
		s.X, s.Y = 0, 0
		s.Effect = &sprite.Effect{Flash: sprite.Silhouette(core.RGB(0xff0000))}
		s.ColorMatrix = &inv

		batch := &sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&s}}
		var d core.Drawing
		batch.Draw(&d)
		out := renderDrawing(t, 16, 16, &d)
		// Red silhouette (255,0,0) inverted -> cyan (0,255,255).
		p := out.RGBAAt(8, 8)
		if p.R > 2 || p.G < 253 || p.B < 253 || p.A != 255 {
			t.Fatalf("Silhouette(red) + Invert pixel = %v, want cyan (0,255,255,255)", p)
		}
	})
}

// renderFilteredSpriteGPU executes the FilterStack's capture and filter stages
// through nsgotest.Render on the real GPU using Pixels-backed stage handoffs.
// Workaround for https://github.com/nsgo-dev/nsgo/issues/5272, where macOS
// windowless nsgotest.Render drops host.image inside offscreenImage and races
// with OnMain(endCanvasPass) under -race when an OffscreenCanvas draws images.
func renderFilteredSpriteGPU(t *testing.T, canvasW, canvasH int, fs *sprite.FilterStack, bounds math2d.Rect, drawContent func(d *core.Drawing)) *image.RGBA {
	t.Helper()
	pad := fs.Padding()
	x0 := float32(math.Floor(float64(bounds.X) - float64(pad.Left)))
	y0 := float32(math.Floor(float64(bounds.Y) - float64(pad.Top)))
	x1 := float32(math.Ceil(float64(bounds.X) + float64(bounds.W) + float64(pad.Right)))
	y1 := float32(math.Ceil(float64(bounds.Y) + float64(bounds.H) + float64(pad.Bottom)))
	w, h := int(math.Ceil(float64(x1-x0))), int(math.Ceil(float64(y1-y0)))

	capDraw := core.NewDrawing(nil)
	if x0 != 0 || y0 != 0 {
		capDraw.Translate(-x0, -y0)
	}
	drawContent(capDraw)
	capImg, err := nsgotest.Render(capDraw, core.Size{Width: core.Points(w), Height: core.Points(h)}, 1)
	if err != nil {
		t.Fatalf("nsgotest.Render capture: %v", err)
	}

	curImg := capImg
	capSize := core.Size{Width: core.Points(w), Height: core.Points(h)}
	for i, f := range fs.Filters {
		if f == nil || !f.Active() {
			continue
		}
		passDraw := core.NewDrawing(nil)
		src := core.ImageSource{Pixels: curImg, Size: capSize, Version: uint64(i + 1)}
		if !f.Apply(passDraw, src, 0, 0, float32(w), float32(h)) {
			continue
		}
		nextImg, err := nsgotest.Render(passDraw, capSize, 1)
		if err != nil {
			t.Fatalf("nsgotest.Render filter %d: %v", i, err)
		}
		curImg = nextImg
	}

	finalDraw := core.NewDrawing(nil)
	finalDraw.DrawImageIn(core.ImageSource{Pixels: curImg, Size: capSize, Version: 999}, x0, y0, float32(w), float32(h))
	out, err := nsgotest.Render(finalDraw, core.Size{Width: core.Points(canvasW), Height: core.Points(canvasH)}, 1)
	if err != nil {
		t.Fatalf("nsgotest.Render final composite: %v", err)
	}
	return out
}

// --- 4. Composable 2D FilterStack (DropShadow, Glow, Blur, ColorMatrix, ChainFilter) ---

func TestFilterStackOverflowPaddingBuiltinsDisposeAndResizeReuse(t *testing.T) {
	atlas, _ := makeSolidAtlas(12, 12, color.RGBA{R: 255, G: 60, B: 40, A: 255})
	f := atlas.Frames["box"]

	t.Run("drop_shadow_pads_bounds_without_clipping", func(t *testing.T) {
		shadow := &sprite.DropShadowFilter{
			OffsetX: 6,
			OffsetY: 5,
			Blur:    2,
			Color:   core.RGB(0x000000),
			Alpha:   0.85,
		}
		fs := sprite.NewFilterStack(shadow)
		pad := fs.Padding()
		if pad.Left != 2 || pad.Top != 2 || pad.Right != 8 || pad.Bottom != 7 {
			t.Fatalf("DropShadowFilter padding = %+v, want {Left:2 Top:2 Right:8 Bottom:7}", pad)
		}

		sp := sprite.NewSprite(f)
		sp.X, sp.Y = 12, 12 // occupies [12, 24) x [12, 24)
		sp.Filters = fs

		batch := &sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&sp}}
		var d core.Drawing
		batch.Draw(&d)

		if !hasShaderCompiler {
			if d.Shaded() {
				t.Fatal("nsgo_noshader DropShadowFilter must not emit shader ops")
			}
		} else if !d.Shaded() {
			t.Fatal("expected DropShadowFilter to record GPU shader op")
		}
		if hasShaderCompiler && canRenderCanvasShaders(t) {
			plainSp := sp
			plainSp.Filters = nil
			plainBatch := &sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&plainSp}}
			out := renderFilteredSpriteGPU(t, 44, 44, fs, sp.Bounds(), plainBatch.Draw)
			// Original sprite center (18, 18) stays crisp red.
			pCore := out.RGBAAt(18, 18)
			if pCore.R < 245 || pCore.G > 70 || pCore.A != 255 {
				t.Fatalf("DropShadow core pixel = %v, want crisp red sprite", pCore)
			}
			// Shadow extends outside original [12,24)x[12,24) to (27, 26) (offset +6,+5 from (21,21))!
			pShadow := out.RGBAAt(27, 26)
			if pShadow.A < 100 || pShadow.R > 20 || pShadow.G > 20 || pShadow.B > 20 {
				t.Fatalf("DropShadow overflow pixel at (27,26) = %v, want visible dark shadow outside sprite rect", pShadow)
			}
			// Far outside shadow reach stays transparent.
			if pFar := out.RGBAAt(2, 2); pFar.A != 0 {
				t.Fatalf("far pixel = %v, want transparent", pFar)
			}
		}
		fs.Dispose()
		if !fs.Disposed() || fs.Active() {
			t.Fatal("Disposed FilterStack should report Disposed()=true and Active()=false")
		}
	})

	t.Run("glow_outer_overflow_and_inner_zero_padding", func(t *testing.T) {
		outerGlow := &sprite.GlowFilter{
			Radius:    4,
			Color:     core.RGB(0x00ffff),
			Intensity: 1.8,
		}
		if p := outerGlow.Padding(); p != (sprite.FilterPadding{Left: 4, Top: 4, Right: 4, Bottom: 4}) {
			t.Fatalf("outer GlowFilter padding = %+v, want uniform 4", p)
		}
		innerGlow := &sprite.GlowFilter{
			Radius:    4,
			Color:     core.RGB(0xffff00),
			Intensity: 1.5,
			Inner:     true,
		}
		if p := innerGlow.Padding(); p != (sprite.FilterPadding{}) {
			t.Fatalf("inner GlowFilter padding = %+v, want zero", p)
		}

		sp := sprite.NewSprite(f)
		sp.X, sp.Y = 12, 12 // [12, 24) x [12, 24)
		outerFS := sprite.NewFilterStack(outerGlow)
		sp.Filters = outerFS
		batch := &sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&sp}}
		var d core.Drawing
		batch.Draw(&d)

		if hasShaderCompiler && canRenderCanvasShaders(t) {
			plainSp := sp
			plainSp.Filters = nil
			plainBatch := &sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&plainSp}}
			out := renderFilteredSpriteGPU(t, 40, 40, outerFS, sp.Bounds(), plainBatch.Draw)
			// 2px outside original sprite bounds at (25, 18) must show cyan glow!
			pHalo := out.RGBAAt(25, 18)
			if pHalo.A < 30 || pHalo.G < 20 || pHalo.B < 20 || pHalo.R > 10 {
				t.Fatalf("outer Glow overflow pixel at (25,18) = %v, want cyan halo outside sprite bounds", pHalo)
			}
			// Center of sprite stays crisp red.
			pCore := out.RGBAAt(18, 18)
			if pCore.R < 245 || pCore.A != 255 {
				t.Fatalf("outer Glow core pixel = %v, want crisp red", pCore)
			}

			// Inner glow tints boundary pixel (12, 18) toward yellow while leaving outer (10, 18) transparent.
			innerFS := sprite.NewFilterStack(innerGlow)
			sp.Filters = innerFS
			d.Reset()
			batch.Draw(&d)
			outIn := renderFilteredSpriteGPU(t, 40, 40, innerFS, sp.Bounds(), plainBatch.Draw)
			if pOut := outIn.RGBAAt(10, 18); pOut.A != 0 {
				t.Fatalf("inner Glow leaked outside sprite rect: %v", pOut)
			}
			pEdge := outIn.RGBAAt(12, 18)
			if pEdge.G <= 90 {
				t.Fatalf("inner Glow edge pixel (12,18) = %v, want green channel boosted by yellow inner glow", pEdge)
			}
		}
	})

	t.Run("blur_colormatrix_and_chain_filters", func(t *testing.T) {
		blur := &sprite.BlurFilter{Radius: 3, Passes: 2}
		if p := blur.Padding(); p != (sprite.FilterPadding{Left: 6, Top: 6, Right: 6, Bottom: 6}) {
			t.Fatalf("BlurFilter(r=3,p=2) padding = %+v, want uniform 6", p)
		}

		cmf := &sprite.ColorMatrixFilter{Matrix: sprite.Grayscale()}
		if p := cmf.Padding(); p != (sprite.FilterPadding{}) {
			t.Fatalf("ColorMatrixFilter padding = %+v, want zero", p)
		}

		// ChainFilter wrapping a postfx.Chain with MaxSampleOffset.
		chain, err := postfx.Compile(postfx.ColorMatrixEffect())
		if err != nil {
			t.Fatalf("postfx.Compile: %v", err)
		}
		cf := sprite.NewChainFilter(chain, []core.Uniforms{postfx.InvertColorMatrix().Uniforms()}, nil)
		cf.ExtraPadding = sprite.UniformFilterPadding(2)
		if p := cf.Padding(); p != (sprite.FilterPadding{Left: 2, Top: 2, Right: 2, Bottom: 2}) {
			t.Fatalf("ChainFilter padding = %+v, want uniform 2", p)
		}

		// Verify ColorMatrixFilter & ChainFilter execute cleanly on GPU and degrade cleanly on nsgo_noshader.
		sp := sprite.NewSprite(f)
		sp.X, sp.Y = 8, 8
		cmFS := sprite.NewFilterStack(cmf)
		sp.Filters = cmFS
		batch := &sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&sp}}
		var d core.Drawing
		batch.Draw(&d)
		if hasShaderCompiler && canRenderCanvasShaders(t) {
			plainSp := sp
			plainSp.Filters = nil
			plainBatch := &sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&plainSp}}
			out := renderFilteredSpriteGPU(t, 28, 28, cmFS, sp.Bounds(), plainBatch.Draw)
			p := out.RGBAAt(14, 14)
			if absDiff(p.R, p.G) > 3 || absDiff(p.G, p.B) > 3 || p.A != 255 {
				t.Fatalf("ColorMatrixFilter(Grayscale) pixel = %v, want grayscale", p)
			}
		}

		cfFS := sprite.NewFilterStack(cf)
		sp.Filters = cfFS
		d.Reset()
		batch.Draw(&d)
		if hasShaderCompiler && canRenderCanvasShaders(t) {
			plainSp := sp
			plainSp.Filters = nil
			plainBatch := &sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&plainSp}}
			out := renderFilteredSpriteGPU(t, 28, 28, cfFS, sp.Bounds(), plainBatch.Draw)
			p := out.RGBAAt(14, 14)
			// Inverted (255, 60, 40) -> (0, 195, 215).
			if p.R > 3 || absDiff(p.G, 195) > 3 || absDiff(p.B, 215) > 3 || p.A != 255 {
				t.Fatalf("ChainFilter(Invert) pixel = %v, want ~(0,195,215,255)", p)
			}
		}

		// Verify BlurFilter records a valid multi-pass OffscreenCanvas DAG and disposes cleanly.
		sp.Filters = sprite.NewFilterStack(blur)
		d.Reset()
		batch.Draw(&d)
		if len(d.Ops) == 0 {
			t.Fatal("BlurFilter recorded 0 ops")
		}
		if !hasShaderCompiler && d.Shaded() {
			t.Fatal("nsgo_noshader BlurFilter must not record shader ops")
		}

		// Verify NewPipelineFilter wraps a multi-pass *postfx.Pipeline cleanly.
		blurPipe, blurU, err := postfx.NewBlurPipeline(postfx.BlurConfig{Radius: 2, Passes: 1})
		if err != nil {
			t.Fatalf("postfx.NewBlurPipeline: %v", err)
		}
		pf := sprite.NewPipelineFilter(blurPipe, sprite.UniformFilterPadding(2), blurU, nil)
		sp.Filters = sprite.NewFilterStack(pf)
		d.Reset()
		batch.Draw(&d)
		if len(d.Ops) == 0 {
			t.Fatal("NewPipelineFilter recorded 0 ops")
		}
		if !hasShaderCompiler && d.Shaded() {
			t.Fatal("nsgo_noshader NewPipelineFilter must not record shader ops")
		}
		sp.Filters.Dispose()
		blur.Dispose()
		cf.Dispose()
		cmf.Dispose()
	})

	t.Run("batch_filter_reuses_offscreen_id_across_resizes_and_disposes", func(t *testing.T) {
		fs := sprite.NewFilterStack(&sprite.DropShadowFilter{OffsetX: 3, OffsetY: 3, Blur: 1, Alpha: 0.7})
		s1 := sprite.NewSprite(f)
		s1.X, s1.Y = 4, 4
		s2 := sprite.NewSprite(f)
		s2.X, s2.Y = 10, 4
		batch := &sprite.Batch{Atlas: atlas, Filters: fs, Sprites: []*sprite.Sprite{&s1, &s2}}

		extractCaptureID := func(d *core.Drawing) (uint64, uint64) {
			// In nsgo_noshader DrawImageIn stores Offscreen in d.Images.
			for _, img := range d.Images {
				if img.Offscreen != nil {
					return img.Offscreen.ID, img.Offscreen.Version
				}
			}
			return 0, 0
		}

		var d1 core.Drawing
		batch.Draw(&d1)
		if fs.ResizeCount() != 0 {
			t.Fatalf("initial ResizeCount = %d, want 0", fs.ResizeCount())
		}

		// Move s2 to resize batch content bounds; ResizeCount increments while reusing slot ID.
		s2.X = 30
		var d2 core.Drawing
		batch.Draw(&d2)
		if fs.ResizeCount() != 1 {
			t.Fatalf("after resize ResizeCount = %d, want 1", fs.ResizeCount())
		}
		// Same dimensions on third draw must NOT bump ResizeCount.
		var d3 core.Drawing
		batch.Draw(&d3)
		if fs.ResizeCount() != 1 {
			t.Fatalf("steady-state ResizeCount = %d, want 1", fs.ResizeCount())
		}

		if !hasShaderCompiler {
			id1, v1 := extractCaptureID(&d1)
			id2, v2 := extractCaptureID(&d2)
			id3, v3 := extractCaptureID(&d3)
			if id1 == 0 || id1 != id2 || id2 != id3 {
				t.Fatalf("offscreen capture ID changed across frames: %#x -> %#x -> %#x", id1, id2, id3)
			}
			if id1&(1<<60) == 0 || id1&(1<<61) != 0 || id1&(1<<62) != 0 {
				t.Fatalf("capture ID %#x outside disjoint spriteFilterOffscreenIDBase (1<<60)", id1)
			}
			if v2 <= v1 || v3 <= v2 {
				t.Fatalf("capture Version did not advance across frames: %d -> %d -> %d", v1, v2, v3)
			}
		}

		// Dispose is idempotent and stops allocating offscreen canvases on direct FilterStack.Draw.
		fs.Dispose()
		fs.Dispose()
		var dAfter core.Drawing
		fs.Draw(&dAfter, math2d.Rect{X: 0, Y: 0, W: 20, H: 20}, func(off *core.Drawing) {
			off.FillRect(0, 0, 10, 10)
		})
		if len(dAfter.Ops) != 0 {
			t.Fatalf("disposed FilterStack.Draw recorded %d ops, want 0", len(dAfter.Ops))
		}
	})

	t.Run("nan_inf_and_zero_size_safety", func(t *testing.T) {
		nan := float32(math.NaN())
		inf := float32(math.Inf(1))
		negInf := float32(math.Inf(-1))

		ds := &sprite.DropShadowFilter{OffsetX: nan, OffsetY: inf, Blur: nan, Alpha: nan}
		if ds.Active() || ds.Padding() != (sprite.FilterPadding{}) {
			t.Fatalf("NaN DropShadowFilter should be inactive with zero padding")
		}
		dsInf := &sprite.DropShadowFilter{OffsetX: inf, OffsetY: negInf, Blur: inf, Alpha: inf}
		if p := dsInf.Padding(); p.Left > 256 || p.Right > 256 || p.Top > 256 || p.Bottom > 256 {
			t.Fatalf("Inf DropShadowFilter padding not safely clamped: %+v", p)
		}

		gl := &sprite.GlowFilter{Radius: nan, Intensity: inf}
		if gl.Active() || gl.Padding() != (sprite.FilterPadding{}) {
			t.Fatalf("NaN GlowFilter should be inactive")
		}
		bl := &sprite.BlurFilter{Radius: nan, Passes: -5}
		if bl.Active() || bl.Padding() != (sprite.FilterPadding{}) {
			t.Fatalf("NaN BlurFilter should be inactive")
		}

		fs := sprite.NewFilterStack(&sprite.DropShadowFilter{OffsetX: 2, OffsetY: 2, Alpha: 0.5})
		var d core.Drawing
		for _, badRect := range []math2d.Rect{
			{X: 0, Y: 0, W: 0, H: 10},
			{X: 0, Y: 0, W: -5, H: 10},
			{X: nan, Y: 0, W: 10, H: 10},
			{X: 0, Y: 0, W: inf, H: 10},
		} {
			fs.Draw(&d, badRect, func(off *core.Drawing) {
				off.FillRect(0, 0, 10, 10)
			})
		}
		if len(d.Ops) != 0 {
			t.Fatalf("invalid bounds recorded %d ops, want 0", len(d.Ops))
		}
	})
}

func absDiff(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

// --- 5. Adversarial review regression tests ---

type emptyPipelineStub struct {
	disposed bool
	draws    int
}

func (p *emptyPipelineStub) Len() int       { return 0 }
func (p *emptyPipelineStub) Disposed() bool { return p.disposed }
func (p *emptyPipelineStub) Draw(_ *core.Drawing, _ core.ImageSource, _ core.Bounds, _ []core.Uniforms, _ []core.ImageSource) {
	p.draws++
}
func (p *emptyPipelineStub) Dispose() { p.disposed = true }

func TestSpriteTintPlusColorMatrixGPUCPUParity(t *testing.T) {
	// Non-commutative combination: Tint (0.5, 0, 0, 1) followed by Brightness(+0.25).
	// Tint-before-ColorMatrix on white (255,255,255) yields ~(191, 64, 64, 255).
	// Tint-after-ColorMatrix would wrongly yield ~(128, 0, 0, 255).
	atlas, _ := makeSolidAtlas(10, 10, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	f := atlas.Frames["box"]

	bright := sprite.Brightness(0.25)
	s := sprite.NewSprite(f)
	s.X, s.Y = 2, 2
	s.Tint = core.RGB(0x800000)
	s.ColorMatrix = &bright

	batch := &sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&s}}
	var d core.Drawing
	batch.Draw(&d)

	out := renderDrawing(t, 16, 16, &d)
	p := out.RGBAAt(6, 6)
	if absDiff(p.R, 191) > 4 || absDiff(p.G, 64) > 4 || absDiff(p.B, 64) > 4 || p.A != 255 {
		t.Fatalf("Sprite.Tint + Sprite.ColorMatrix pixel = %v, want ~(191,64,64,255) (Tint before ColorMatrix)", p)
	}

	// Same check when ColorMatrix comes from Batch.ColorMatrix.
	s2 := sprite.NewSprite(f)
	s2.X, s2.Y = 2, 2
	s2.Tint = core.RGB(0x800000)
	b2 := &sprite.Batch{Atlas: atlas, ColorMatrix: &bright, Sprites: []*sprite.Sprite{&s2}}
	d.Reset()
	b2.Draw(&d)
	out2 := renderDrawing(t, 16, 16, &d)
	p2 := out2.RGBAAt(6, 6)
	if absDiff(p2.R, 191) > 4 || absDiff(p2.G, 64) > 4 || absDiff(p2.B, 64) > 4 || p2.A != 255 {
		t.Fatalf("Sprite.Tint + Batch.ColorMatrix pixel = %v, want ~(191,64,64,255)", p2)
	}
}

func TestSpriteShaderWithFiltersAndBatchShaderWithSpriteColorMatrixPrecedence(t *testing.T) {
	if !hasShaderCompiler {
		t.Skip("custom GPU shaders require shader compiler")
	}
	blueProg, err := core.CompileShader(`package main
func Fragment(dst vec4, pos vec2) vec4 {
	c := image0At(dst.xy)
	return vec4(0.0, 0.0, c.a, c.a)
}
`)
	if err != nil {
		t.Fatalf("CompileShader: %v", err)
	}
	bluePaint := blueProg.Paint(nil)

	atlas, _ := makeSolidAtlas(10, 10, color.RGBA{R: 240, G: 40, B: 20, A: 255})
	f := atlas.Frames["box"]

	t.Run("sprite_shader_plus_sprite_filters", func(t *testing.T) {
		fs := sprite.NewFilterStack(&sprite.DropShadowFilter{OffsetX: 4, OffsetY: 4, Blur: 1, Alpha: 0.9})
		defer fs.Dispose()
		sp := sprite.NewSprite(f)
		sp.X, sp.Y = 6, 6
		sp.Shader = bluePaint
		sp.Filters = fs

		batch := &sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&sp}}
		var d core.Drawing
		batch.Draw(&d)
		if !d.Shaded() {
			t.Fatal("Sprite.Shader + Sprite.Filters did not mark drawing shaded")
		}
		if canRenderCanvasShaders(t) {
			plainSp := sp
			plainSp.Filters = nil
			plainBatch := &sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&plainSp}}
			out := renderFilteredSpriteGPU(t, 28, 28, fs, sp.Bounds(), plainBatch.Draw)
			// Sprite core must be blue from Sprite.Shader, and drop shadow must appear at (18, 18).
			if pCore := out.RGBAAt(10, 10); pCore.R > 5 || pCore.G > 5 || pCore.B < 245 || pCore.A != 255 {
				t.Fatalf("Sprite.Shader + Filters core pixel = %v, want pure blue", pCore)
			}
			if pShadow := out.RGBAAt(18, 18); pShadow.A < 100 || pShadow.B > 25 {
				t.Fatalf("Sprite.Shader + Filters shadow pixel = %v, want visible dark shadow", pShadow)
			}
		}
	})

	t.Run("batch_shader_vs_sprite_colormatrix_precedence", func(t *testing.T) {
		inv := sprite.Invert()
		sBatchShaded := sprite.NewSprite(f)
		sBatchShaded.X, sBatchShaded.Y = 2, 2
		sCMOverride := sprite.NewSprite(f)
		sCMOverride.X, sCMOverride.Y = 16, 2
		sCMOverride.ColorMatrix = &inv

		batch := &sprite.Batch{
			Atlas:   atlas,
			Shader:  bluePaint,
			Sprites: []*sprite.Sprite{&sBatchShaded, &sCMOverride},
		}
		var d core.Drawing
		batch.Draw(&d)
		if canRenderCanvasShaders(t) {
			out := renderDrawing(t, 32, 16, &d)
			// First sprite uses Batch.Shader -> pure blue (0, 0, 255).
			if p1 := out.RGBAAt(6, 6); p1.R > 5 || p1.G > 5 || p1.B < 245 {
				t.Fatalf("Batch.Shader sprite pixel = %v, want pure blue", p1)
			}
			// Second sprite overrides Batch.Shader with Sprite.ColorMatrix (Invert of 240,40,20 -> 15,215,235).
			if p2 := out.RGBAAt(20, 6); absDiff(p2.R, 15) > 4 || absDiff(p2.G, 215) > 4 || absDiff(p2.B, 235) > 4 {
				t.Fatalf("Sprite.ColorMatrix override pixel = %v, want ~(15,215,235)", p2)
			}
		}
	})
}

func TestRotatedFlippedGPUEffectAndThickOutlineFallback(t *testing.T) {
	t.Run("rotated_and_mirrored_gpu_effect", func(t *testing.T) {
		atlas, _ := makeSolidAtlas(10, 10, color.RGBA{R: 220, G: 40, B: 40, A: 255})
		f := atlas.Frames["box"]

		s := sprite.NewSprite(f)
		s.X, s.Y = 24, 24
		s.OriginX, s.OriginY = 5, 5
		s.ScaleX = -1
		s.Rotation = float32(math.Pi / 4)
		s.Effect = &sprite.Effect{
			Flash:   sprite.Silhouette(core.RGB(0x00ff00)),
			Outline: sprite.Outline{Color: core.RGB(0xffffff), Thickness: 2},
		}

		batch := &sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&s}}
		var d core.Drawing
		batch.Draw(&d)

		out := renderDrawing(t, 48, 48, &d)
		// Center of sprite at (24, 24) must be green silhouette.
		if p := out.RGBAAt(24, 24); p.R > 10 || p.G < 240 || p.B > 10 || p.A != 255 {
			t.Fatalf("rotated/mirrored Effect center pixel = %v, want green silhouette", p)
		}
		// Along rotated diamond tip ~8px away from center (24, 24-8) = (24, 16) must show white outline.
		foundOutline := false
		for dy := 6; dy <= 10; dy++ {
			if p := out.RGBAAt(24, 24-dy); p.R > 220 && p.G > 220 && p.B > 220 && p.A > 200 {
				foundOutline = true
				break
			}
		}
		if !foundOutline {
			t.Fatal("rotated/mirrored GPU Effect missing white outline near rotated corner")
		}
	})

	t.Run("thick_outline_on_thin_sprite_has_no_hollow_ring", func(t *testing.T) {
		// 1px-wide vertical bar inside a 20x20 transparent frame.
		img := image.NewRGBA(image.Rect(0, 0, 20, 20))
		for y := 6; y < 14; y++ {
			img.SetRGBA(10, y, color.RGBA{R: 255, G: 0, B: 0, A: 255})
		}
		atlas := &sprite.Atlas{
			Image: core.ImageSource{Pixels: img, Version: 1},
			Frames: map[string]sprite.Frame{
				"bar": {Name: "bar", X: 0, Y: 0, W: 20, H: 20, Width: 20, Height: 20},
			},
		}
		s := sprite.NewSprite(atlas.Frames["bar"])
		s.X, s.Y = 8, 8
		s.Effect = &sprite.Effect{
			Outline: sprite.Outline{Color: core.RGB(0x00ffff), Thickness: 6},
		}

		batch := &sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&s}}
		var d core.Drawing
		batch.Draw(&d)
		// Pixel-backed atlas with Thickness > 4 falls back to exact CPU EDT (not shaded).
		if d.Shaded() {
			t.Fatal("expected pixel-backed atlas with Outline.Thickness > 4 to fall back to exact CPU EDT")
		}
		out := renderDrawing(t, 40, 40, &d)
		// Bar is at x=18, y=14..21. Every distance 1..6 horizontally to the right (x=19..24, y=18) MUST be solid cyan!
		for dx := 1; dx <= 6; dx++ {
			p := out.RGBAAt(18+dx, 18)
			if p.R > 5 || p.G < 245 || p.B < 245 || p.A != 255 {
				t.Fatalf("thick outline hollow gap at dx=%d: got %v, want solid cyan", dx, p)
			}
		}

		// URI-only atlas with Thickness > 4 still runs on GPU shader when available (no CPU pixels).
		if hasShaderCompiler {
			uriAtlas := &sprite.Atlas{
				Image: core.ImageSource{URI: "https://example.com/bar.png", Size: core.Size{Width: 20, Height: 20}},
				Frames: map[string]sprite.Frame{
					"bar": {Name: "bar", X: 0, Y: 0, W: 20, H: 20, Width: 20, Height: 20},
				},
			}
			uriBatch := &sprite.Batch{Atlas: uriAtlas, Sprites: []*sprite.Sprite{&s}}
			d.Reset()
			uriBatch.Draw(&d)
			if !d.Shaded() {
				t.Fatal("expected URI-only atlas with Outline.Thickness > 4 to stay on GPU shader path")
			}
		}
	})
}

func TestChainFilterDisposedAndEmptyPipelineFallback(t *testing.T) {
	atlas, _ := makeSolidAtlas(10, 10, color.RGBA{R: 200, G: 60, B: 40, A: 255})
	f := atlas.Frames["box"]

	blurPipe, blurU, err := postfx.NewBlurPipeline(postfx.BlurConfig{Radius: 2, Passes: 1})
	if err != nil {
		t.Fatalf("postfx.NewBlurPipeline: %v", err)
	}
	blurPipe.Dispose()

	// 1. Disposed Pipeline alone MUST be inactive so FilterStack draws pass-through instead of dropping content!
	cfDisposed := sprite.NewPipelineFilter(blurPipe, sprite.UniformFilterPadding(2), blurU, nil)
	if cfDisposed.Active() {
		t.Fatal("ChainFilter with disposed Pipeline reported Active()=true, want false")
	}
	var d core.Drawing
	if cfDisposed.Apply(&d, atlas.Image, 0, 0, 10, 10) {
		t.Fatal("ChainFilter.Apply with disposed Pipeline returned true, want false")
	}

	fs := sprite.NewFilterStack(cfDisposed)
	sp := sprite.NewSprite(f)
	sp.X, sp.Y = 2, 2
	sp.Filters = fs
	batch := &sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&sp}}
	d.Reset()
	batch.Draw(&d)
	if len(d.Ops) == 0 {
		t.Fatal("sprite with disposed ChainFilter pipeline was silently dropped")
	}
	out := renderDrawing(t, 16, 16, &d)
	if p := out.RGBAAt(6, 6); p.R < 190 || p.A != 255 {
		t.Fatalf("sprite with disposed ChainFilter pipeline pixel = %v, want unfiltered pass-through red", p)
	}

	// 2. Empty (or disposed) Pipeline alongside valid Chain MUST fall through to Chain!
	chain, err := postfx.Compile(postfx.ColorMatrixEffect())
	if err != nil {
		t.Fatalf("postfx.Compile: %v", err)
	}
	emptyPipe := &emptyPipelineStub{}
	cfBoth := &sprite.ChainFilter{
		Pipeline: emptyPipe,
		Chain:    chain,
		Uniforms: []core.Uniforms{postfx.InvertColorMatrix().Uniforms()},
	}
	if !cfBoth.Active() {
		t.Fatal("ChainFilter with empty Pipeline + valid Chain reported Active()=false")
	}
	d.Reset()
	applied := cfBoth.Apply(&d, atlas.Image, 0, 0, 10, 10)
	if emptyPipe.draws != 0 {
		t.Fatalf("empty Pipeline.Draw called %d times, want 0", emptyPipe.draws)
	}
	if hasShaderCompiler && !applied {
		t.Fatal("ChainFilter with empty Pipeline + valid Chain did not fall through to Chain")
	}
}
