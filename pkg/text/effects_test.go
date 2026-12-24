package text

import (
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

func TestSDFOptionsDrawEffectsOutline(t *testing.T) {
	st := SDFOptions{Effects: TextEffects{Outline: 2, OutlineColor: 0xff0000ff}}.styleForEm(20)
	if !(math.Abs(float64(st.outline-0.1)) <= 1e-6) || st.outlineColor != 0xff0000ff {
		t.Fatalf("Effects outline not converted from points to ems: %+v", st)
	}
	st = SDFOptions{Outline: 0.2, OutlineColor: 0x00ff00ff, Effects: TextEffects{Outline: 2, OutlineColor: 0xff0000ff}}.styleForEm(20)
	if st.outline != 0.2 || st.outlineColor != 0x00ff00ff {
		t.Fatalf("SDFOptions.Outline should win over Effects: %+v", st)
	}
	st = SDFOptions{Effects: TextEffects{Outline: 2}}.styleForEm(20)
	if st.outline != 0 || st.outlineColor != 0 {
		t.Fatalf("an outline without a color must draw nothing: %+v", st)
	}
}

// buildTestBitmapFont constructs a crisp pixel-art bitmap font with white RGBA glyphs
// for H, U, D, !, A, B, C, and space, so golden tests exercise real bitmap glyph silhouettes.
func buildTestBitmapFont() *Font {
	patterns := map[rune][7]uint8{
		'H': {0x11, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
		'U': {0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
		'D': {0x1E, 0x11, 0x11, 0x11, 0x11, 0x11, 0x1E},
		'!': {0x04, 0x04, 0x04, 0x04, 0x04, 0x00, 0x04},
		'A': {0x0E, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
		'B': {0x1E, 0x11, 0x11, 0x1E, 0x11, 0x11, 0x1E},
		'C': {0x0E, 0x11, 0x10, 0x10, 0x10, 0x11, 0x0E},
	}
	order := []rune{'H', 'U', 'D', '!', 'A', 'B', 'C'}
	cellW, cellH := 10, 14
	page := image.NewRGBA(image.Rect(0, 0, len(order)*cellW, cellH))
	glyphs := make(map[rune]Glyph, len(order)+1)
	glyphs[' '] = Glyph{ID: ' ', XAdvance: 8, Page: 0}

	for i, r := range order {
		ox := i * cellW
		pat := patterns[r]
		for row := range 7 {
			for col := range 5 {
				if pat[row]&(1<<(4-col)) != 0 {
					// Draw each pixel at 2x2 for clear, crisp strokes at scale 1.
					for dy := range 2 {
						for dx := range 2 {
							page.SetRGBA(ox+col*2+dx, row*2+dy, color.RGBA{R: 255, G: 255, B: 255, A: 255})
						}
					}
				}
			}
		}
		glyphs[r] = Glyph{
			ID:       r,
			Frame:    sprite.Frame{X: float32(ox), Y: 0, W: float32(cellW), H: float32(cellH)},
			XOffset:  0,
			YOffset:  2,
			XAdvance: float32(cellW + 2),
			Page:     0,
		}
	}

	return &Font{
		Face:       "PixelTest",
		Size:       16,
		LineHeight: 20,
		Base:       16,
		Pages: map[int]*sprite.Atlas{
			0: {Image: core.ImageSource{Pixels: page}},
		},
		Glyphs: glyphs,
	}
}

// buildTestSDFFont constructs a deterministic single-channel SDF font with glyphs H, U, D, !
// using GenerateSDF over solid glyph masks.
func buildTestSDFFont() *SDFFont {
	patterns := map[rune][7]uint8{
		'H': {0x11, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
		'U': {0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
		'D': {0x1E, 0x11, 0x11, 0x11, 0x11, 0x11, 0x1E},
		'!': {0x04, 0x04, 0x04, 0x04, 0x04, 0x00, 0x04},
	}
	order := []rune{'H', 'U', 'D', '!'}
	pad := 8
	cellW, cellH := 15+2*pad, 21+2*pad
	atlasW := len(order) * cellW
	atlasH := cellH
	alpha := make([]byte, atlasW*atlasH)
	glyphs := make(map[rune]Glyph, len(order)+1)
	glyphs[' '] = Glyph{ID: ' ', XAdvance: 14, Page: 0}

	for i, r := range order {
		ox := i * cellW
		pat := patterns[r]
		for row := range 7 {
			for col := range 5 {
				if pat[row]&(1<<(4-col)) != 0 {
					for dy := range 3 {
						for dx := range 3 {
							px := ox + pad + col*3 + dx
							py := pad + row*3 + dy
							alpha[py*atlasW+px] = 255
						}
					}
				}
			}
		}
		glyphs[r] = Glyph{
			ID:       r,
			Frame:    sprite.Frame{X: float32(ox), Y: 0, W: float32(cellW), H: float32(cellH)},
			XOffset:  -float32(pad),
			YOffset:  -float32(pad) + 3,
			XAdvance: 20,
			Page:     0,
		}
	}

	spread := 6
	sdfPix := GenerateSDF(alpha, atlasW, atlasH, spread)
	return &SDFFont{
		Face:          "SDFTest",
		Size:          24,
		LineHeight:    30,
		Base:          24,
		Field:         FieldSDF,
		DistanceRange: float32(spread * 2),
		Glyphs:        glyphs,
		pages: map[int]*fieldPage{
			0: {w: atlasW, h: atlasH, channels: 1, pix: sdfPix},
		},
	}
}

func TestBitmapTextEffectsGoldenAndMetrics(t *testing.T) {
	f := buildTestBitmapFont()
	d := &core.Drawing{}

	// Row 1: outline + shadow on bright sky background.
	f.Draw(d, "HUD!", 12, 8, Options{
		Effects: TextEffects{
			Outline:      1,
			OutlineColor: core.RGB(0x000000),
			Shadow:       core.Point{X: 2, Y: 2},
			ShadowColor:  core.RGBA(0x000000, 0.5),
		},
	})
	// Row 2: underline + strikethrough positioned from font metrics.
	row2Y := float32(34)
	f.Draw(d, "ABC", 12, row2Y, Options{
		Effects: TextEffects{
			Outline:      1,
			OutlineColor: core.RGB(0x111827),
			Underline:    true,
			Strike:       true,
		},
	})

	// Verify metric-derived underline & strike positions relative to baseline.
	dm := bitmapDecorationMetrics(row2Y, f.LineHeight, f.Base, 1)
	baselineY := row2Y + f.Base
	if !(dm.underlineY > baselineY) {
		t.Fatalf("underlineY (%v) must sit below baseline (%v)", dm.underlineY, baselineY)
	}
	if !(dm.strikeY < baselineY) || !(dm.strikeY > row2Y) {
		t.Fatalf("strikeY (%v) must sit between line top (%v) and baseline (%v)", dm.strikeY, row2Y, baselineY)
	}
	if !(dm.thickness >= 1) {
		t.Fatalf("thickness (%v) must be at least 1", dm.thickness)
	}

	img := gametest.RenderOps(96, 68, d, gametest.RenderOptions{
		Background: color.RGBA{R: 232, G: 244, B: 252, A: 255},
	})
	gametest.AssertGolden(t, "bitmap_effects", img)
}

func TestSDFTextEffectsGoldenAndMetrics(t *testing.T) {
	f := buildTestSDFFont()
	d := &core.Drawing{}

	// Row 1: outline (points via TextEffects) + drop shadow.
	f.Draw(d, "HUD!", 12, 10, SDFOptions{
		Size:  24,
		Color: core.RGB(0xffffff),
		Effects: TextEffects{
			Outline:      2,
			OutlineColor: core.RGB(0x000000),
			Shadow:       core.Point{X: 2, Y: 3},
			ShadowColor:  core.RGBA(0x000000, 0.5),
		},
	})
	// Row 2: underline + strikethrough from SDF font metrics.
	row2Y := float32(46)
	f.Draw(d, "HUD", 12, row2Y, SDFOptions{
		Size:  20,
		Color: core.RGB(0xfffbeb),
		Effects: TextEffects{
			Outline:      1.5,
			OutlineColor: core.RGB(0x1e293b),
			Underline:    true,
			Strike:       true,
		},
	})

	scale := f.emScale(20)
	dm := bitmapDecorationMetrics(row2Y, f.LineHeight, f.Base, scale)
	baselineY := row2Y + f.Base*scale
	if !(dm.underlineY > baselineY) {
		t.Fatalf("SDF underlineY (%v) must sit below baseline (%v)", dm.underlineY, baselineY)
	}
	if !(dm.strikeY < baselineY) || !(dm.strikeY > row2Y) {
		t.Fatalf("SDF strikeY (%v) must sit between line top (%v) and baseline (%v)", dm.strikeY, row2Y, baselineY)
	}

	img := gametest.RenderOps(116, 86, d, gametest.RenderOptions{
		Background: color.RGBA{R: 232, G: 244, B: 252, A: 255},
	})
	gametest.AssertGolden(t, "sdf_effects", img)
}

func TestPlatformTextEffectsGoldenAndMetrics(t *testing.T) {
	d := &core.Drawing{}
	font := core.Font{Size: 10}

	// Row 1: outline + shadowed + blurred platform text.
	DrawPlatform(d, "SCORE 99", 10, 18, PlatformStyle{
		Font:  font,
		Color: core.RGB(0xffffff),
		Effects: TextEffects{
			Outline:      1.5,
			OutlineColor: core.RGB(0x000000),
			Shadow:       core.Point{X: 2, Y: 2},
			ShadowColor:  core.RGBA(0x000000, 0.6),
			ShadowBlur:   1.5,
		},
	})
	// Row 2: underline + strikethrough from platform font metrics.
	row2Y := float32(38)
	DrawPlatform(d, "BONUS", 10, row2Y, PlatformStyle{
		Font:  font,
		Color: core.RGB(0xffffff),
		Effects: TextEffects{
			Outline:      1,
			OutlineColor: core.RGB(0x0f172a),
			Underline:    true,
			Strike:       true,
		},
	})

	// Verify draw ops include DrawShadow, DrawStrokeText, DrawFillText, and FillRect for decorations.
	var sawShadow, sawStroke, sawFill, sawRect bool
	for _, op := range d.Ops {
		switch op.Kind {
		case core.DrawShadow:
			sawShadow = true
		case core.DrawStrokeText:
			sawStroke = true
		case core.DrawFillText:
			sawFill = true
		case core.DrawRect:
			sawRect = true
		}
	}
	if !sawShadow || !sawStroke || !sawFill || !sawRect {
		t.Fatalf("expected shadow=%v stroke=%v fill=%v rect=%v all true", sawShadow, sawStroke, sawFill, sawRect)
	}

	// Verify metric-derived underline & strike positions from TextMetrics.
	tm := d.TextMetrics("Mg", font)
	dm := platformDecorationMetrics(row2Y, tm.Ascent, tm.Descent, float32(font.Size))
	if !(dm.underlineY > row2Y) {
		t.Fatalf("platform underlineY (%v) must sit below alphabetic baseline (%v)", dm.underlineY, row2Y)
	}
	if !(dm.strikeY < row2Y) || !(dm.strikeY > row2Y-tm.Ascent) {
		t.Fatalf("platform strikeY (%v) must sit within ascent [%v, %v]", dm.strikeY, row2Y-tm.Ascent, row2Y)
	}

	img := gametest.RenderOps(110, 62, d, gametest.RenderOptions{
		Background: color.RGBA{R: 232, G: 244, B: 252, A: 255},
	})
	gametest.AssertGolden(t, "platform_effects", img)
}

func TestRichTextEffectsTagsParseAndRefuseMalformed(t *testing.T) {
	rt := ParseRich("[outline=2 color=#000]A[/outline][shadow=1,2 color=#0008]B[/shadow][u]C[/u][s]D[/s]")
	if got := rt.PlainText(); got != "ABCD" {
		t.Fatalf("PlainText = %q, want %q", got, "ABCD")
	}
	runs := rt.Runs()
	if len(runs) != 4 {
		t.Fatalf("len(Runs) = %d, want 4: %+v", len(runs), runs)
	}
	if runs[0].Style.Effects.Outline != 2 || runs[0].Style.Effects.OutlineColor != core.RGB(0x000000) {
		t.Fatalf("run[0] outline mismatch: %+v", runs[0].Style.Effects)
	}
	wantShadowCol := core.Color(0x00000088)
	if runs[1].Style.Effects.Shadow != (core.Point{X: 1, Y: 2}) || runs[1].Style.Effects.ShadowColor != wantShadowCol {
		t.Fatalf("run[1] shadow mismatch: %+v (want color %#08x)", runs[1].Style.Effects, uint32(wantShadowCol))
	}
	if !runs[2].Style.Effects.Underline || runs[2].Style.Effects.Strike {
		t.Fatalf("run[2] underline mismatch: %+v", runs[2].Style.Effects)
	}
	if !runs[3].Style.Effects.Strike || runs[3].Style.Effects.Underline {
		t.Fatalf("run[3] strike mismatch: %+v", runs[3].Style.Effects)
	}

	// Nested combination with optional blur.
	combo := ParseRich("[outline=1.5 color=red][shadow=0,0 blur=3 color=#0008][u][s]X[/s][/u][/shadow][/outline]")
	if combo.PlainText() != "X" || len(combo.Tokens) != 1 {
		t.Fatalf("combo parse failed: %+v", combo)
	}
	fx := combo.Tokens[0].Style.Effects
	if fx.Outline != 1.5 || fx.OutlineColor != core.RGB(0xff0000) || fx.ShadowBlur != 3 || !fx.Underline || !fx.Strike {
		t.Fatalf("nested effects mismatch: %+v", fx)
	}

	// Every malformed tag must be refused and preserved verbatim as plain text.
	malformed := []string{
		"[outline]hi[/outline]",
		"[outline=0 color=#000]hi[/outline]",
		"[outline=-2 color=#000]hi[/outline]",
		"[outline=abc color=#000]hi[/outline]",
		"[outline=2 color=notacolor]hi[/outline]",
		"[outline=2 foo=bar]hi[/outline]",
		"[outline=2 color=#000 color=#fff]hi[/outline]",
		"[outline=2 color=#000]unclosed",
		"[shadow]hi[/shadow]",
		"[shadow=1 color=#0008]hi[/shadow]",
		"[shadow=1,2,3]hi[/shadow]",
		"[shadow=a,1]hi[/shadow]",
		"[shadow=1,NaN]hi[/shadow]",
		"[shadow=0,0]hi[/shadow]",
		"[shadow=1,1 color=bogus]hi[/shadow]",
		"[shadow=1,1 blur=-1]hi[/shadow]",
		"[shadow=1,1 unknown=1]hi[/shadow]",
		"[shadow=1,1 color=#0008]unclosed",
		"[u=1]hi[/u]",
		"[u foo=1]hi[/u]",
		"[u]unclosed",
		"[s=1]hi[/s]",
		"[s foo=1]hi[/s]",
		"[s]unclosed",
	}
	for _, src := range malformed {
		got := ParseRich(src)
		if got.PlainText() != src {
			t.Errorf("malformed %q: PlainText = %q, want verbatim fallback", src, got.PlainText())
		}
		for _, tok := range got.Tokens {
			if !tok.Style.Effects.IsZero() {
				t.Errorf("malformed %q: unexpectedly produced effects %+v", src, tok.Style.Effects)
				break
			}
		}
	}
}

func TestRichTextEffectsGolden(t *testing.T) {
	f := buildTestBitmapFont()
	d := &core.Drawing{}

	// Top row: bitmap rich text with outline, shadow, underline, and strike tags.
	rt := ParseRich("[outline=1 color=#000][shadow=2,2 color=#0008]HUD[/shadow][/outline] [outline=1 color=#111827][u]A[/u][s]B[/s][/outline]")
	DrawRich(d, f, rt, core.Point{X: 8, Y: 8}, RichOptions{})

	// Bottom row: platform rich text with the same tags.
	rtPlat := ParseRich("[outline=1.5 color=#000][shadow=2,2 color=#0008]HP[/shadow][/outline] [color=#0f172a][u]100[/u] [s]50[/s][/color]")
	DrawRichPlatform(d, rtPlat, core.Point{X: 8, Y: 44}, PlatformStyle{
		Font:  core.Font{Size: 10},
		Color: core.RGB(0xffffff),
	}, RichOptions{})

	img := gametest.RenderOps(112, 60, d, gametest.RenderOptions{
		Background: color.RGBA{R: 232, G: 244, B: 252, A: 255},
	})
	gametest.AssertGolden(t, "rich_effects", img)
}

func TestBitmapOutlineGlyphCacheAndZeroAllocs(t *testing.T) {
	f := buildTestBitmapFont()
	opts := Options{
		Effects: TextEffects{
			Outline:      1,
			OutlineColor: core.RGB(0x000000),
			Shadow:       core.Point{X: 2, Y: 2},
			ShadowColor:  core.RGBA(0x000000, 0.5),
			Underline:    true,
			Strike:       true,
		},
	}

	d := &core.Drawing{}
	// Warm up both the glyph silhouette cache and drawing backing slices.
	f.Draw(d, "HUD!", 10, 10, opts)
	cachedAfterFirst := f.cachedEffectGlyphCount()
	if cachedAfterFirst == 0 {
		t.Fatal("expected outline and shadow glyph silhouettes to be cached after first draw")
	}

	// Second draw of unchanged text must reuse cached entries without growing cache.
	d.Reset()
	f.Draw(d, "HUD!", 10, 10, opts)
	if got := f.cachedEffectGlyphCount(); got != cachedAfterFirst {
		t.Fatalf("cache grew on unchanged text: got %d, want %d", got, cachedAfterFirst)
	}

	// Steady-state per-frame draw for unchanged text must allocate 0 times.
	allocs := testing.AllocsPerRun(50, func() {
		d.Reset()
		f.Draw(d, "HUD!", 10, 10, opts)
	})
	if allocs != 0 {
		t.Fatalf("unchanged outlined bitmap text allocated %.1f times per frame, want 0", allocs)
	}
}

func BenchmarkBitmapFontDrawOutline(b *testing.B) {
	f := buildTestBitmapFont()
	opts := Options{
		Effects: TextEffects{
			Outline:      1,
			OutlineColor: core.RGB(0x000000),
			Shadow:       core.Point{X: 2, Y: 2},
			ShadowColor:  core.RGBA(0x000000, 0.5),
			Underline:    true,
		},
	}
	d := &core.Drawing{}
	f.Draw(d, "HUD! ABC", 10, 10, opts)

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		d.Reset()
		f.Draw(d, "HUD! ABC", 10, 10, opts)
	}
}

func TestTextEffectsEdgeCasesAndCacheBounds(t *testing.T) {
	// Zero-alpha colors (including non-zero RGB with 0 alpha) must not count as active effects.
	zeroAlpha := TextEffects{
		Outline:      2,
		OutlineColor: core.Color(0xff000000),
		Shadow:       core.Point{X: 2, Y: 2},
		ShadowColor:  core.Color(0x00ff0000),
	}
	if !zeroAlpha.IsZero() {
		t.Fatalf("expected zero-alpha outline/shadow to report IsZero(), got %+v", zeroAlpha)
	}

	// Partial merge inherits unset partner field; core.Transparent suppresses an inherited effect.
	base := TextEffects{
		Outline:      1,
		OutlineColor: core.RGB(0x000000),
		Shadow:       core.Point{X: 1, Y: 1},
		ShadowColor:  core.RGBA(0x000000, 0.5),
	}
	wider := mergeTextEffects(base, TextEffects{Outline: 3})
	if wider.Outline != 3 || wider.OutlineColor != base.OutlineColor {
		t.Fatalf("partial outline merge lost color: %+v", wider)
	}
	suppressed := mergeTextEffects(base, TextEffects{OutlineColor: core.Transparent, ShadowColor: core.Transparent})
	if suppressed.hasOutline() || suppressed.hasShadow() {
		t.Fatalf("core.Transparent override should suppress inherited effects: %+v", suppressed)
	}

	// Huge outline / tiny scale must clamp to maxBitmapOutlineRadius instead of OOMing.
	if got := bitmapOutlineRadius(100000, 0.001); got != maxBitmapOutlineRadius {
		t.Fatalf("bitmapOutlineRadius(100000, 0.001) = %d, want %d", got, maxBitmapOutlineRadius)
	}
	if got := bitmapOutlineRadius(float32(math.NaN()), 1); got != 1 {
		t.Fatalf("bitmapOutlineRadius(NaN, 1) = %d, want 1", got)
	}
	f := buildTestBitmapFont()
	d := &core.Drawing{}
	f.Draw(d, "H", 0, 0, Options{
		Scale: 0.01,
		Effects: TextEffects{
			Outline:      10000,
			OutlineColor: core.RGB(0x000000),
		},
	})
	dc := f.drawCache.Load()
	if dc == nil || dc.glyphBytes <= 0 || dc.glyphBytes > maxBitmapEffectCacheBytes {
		t.Fatalf("unexpected bitmap effect cache byte usage: %+v", dc)
	}
}
