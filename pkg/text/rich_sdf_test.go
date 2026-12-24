package text_test

import (
	"image"
	"image/color"
	"math"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo/core"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/gobolditalic"
	"golang.org/x/image/font/gofont/goitalic"
	"golang.org/x/image/font/gofont/goregular"
)

func makeTestIconSource(w, h int, c color.RGBA) core.ImageSource {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, c)
		}
	}
	return core.ImageSource{Pixels: img, Size: core.Size{Width: core.Points(w), Height: core.Points(h)}}
}

func newDynamicFamily(t *testing.T, glyphSize int) (reg, bold, italic, boldItalic *text.DynamicSDFFont) {
	t.Helper()
	makeOne := func(data []byte) *text.DynamicSDFFont {
		df, err := text.NewDynamicSDFFont(data, text.DynamicSDFConfig{
			GlyphSize: glyphSize,
			Spread:    6,
			PageSize:  256,
			MaxPages:  4,
		})
		if err != nil {
			t.Fatalf("NewDynamicSDFFont: %v", err)
		}
		return df
	}
	return makeOne(goregular.TTF), makeOne(gobold.TTF), makeOne(goitalic.TTF), makeOne(gobolditalic.TTF)
}

func TestRichSDFAllTagsWithPrebakedAndDynamicFonts(t *testing.T) {
	iconImg := makeTestIconSource(16, 16, color.RGBA{R: 255, G: 220, B: 0, A: 255})
	icons := func(name string) (text.Icon, bool) {
		if name == "star" {
			return text.Icon{Image: iconImg, Width: 16, Height: 16}, true
		}
		return text.Icon{}, false
	}

	t.Run("prebaked_sdf_font", func(t *testing.T) {
		base := loadTestSDF(t)
		boldSDF := loadTestSDF(t)
		italicSDF := loadTestSDF(t)

		markup := "[color=#ff4040]I[/color][scale=1.5]O[/scale][b]I[/b][i]O[/i][outline=2 color=#000000]I[/outline][shadow=2,2 color=#00000080]O[/shadow][wave amp=4]I[/wave][shake amp=3]O[/shake][icon=star]"
		rt := text.ParseRich(markup)

		opts := text.RichOptions{
			SDFFont:       base,
			SDFBoldFont:   boldSDF,
			SDFItalicFont: italicSDF,
			SDFSize:       32,
			SDFPixelScale: 2,
			Icons:         icons,
			Color:         core.RGB(0xffffff),
			Elapsed:       0.25,
		}

		lay := text.LayoutRichSDF(nil, rt, opts)
		if len(lay.Placements) != 9 {
			t.Fatalf("prebaked SDF rich placements = %d, want 9", len(lay.Placements))
		}
		// [scale=1.5] placement should be larger than unscaled glyph.
		if !(lay.Placements[1].Scale > lay.Placements[0].Scale) {
			t.Fatalf("expected [scale=1.5] scale (%v) > base scale (%v)", lay.Placements[1].Scale, lay.Placements[0].Scale)
		}
		// [b] and [i] resolved to dedicated SDF variants (no faux bold/italic).
		if lay.Placements[2].SDFFont != boldSDF || lay.Placements[2].FauxBold {
			t.Fatalf("expected [b] to resolve to SDFBoldFont without FauxBold: %+v", lay.Placements[2])
		}
		if lay.Placements[3].SDFFont != italicSDF || lay.Placements[3].FauxItalic {
			t.Fatalf("expected [i] to resolve to SDFItalicFont without FauxItalic: %+v", lay.Placements[3])
		}
		// [icon=star] is last placement.
		if lay.Placements[8].Kind != text.TokenIcon {
			t.Fatalf("expected placement[8] to be TokenIcon, got %v", lay.Placements[8].Kind)
		}

		// MeasureRich dispatches to SDF when bitmap font is nil and opts.SDFFont is set.
		if msz := text.MeasureRich(nil, rt, opts); msz != lay.Size || !(msz.Width > 0) {
			t.Fatalf("MeasureRich(nil, rt, sdfOpts) = %+v, want %+v", msz, lay.Size)
		}

		// DrawRich dispatches to SDF when bitmap font is nil and opts.SDFFont is set.
		d1 := &core.Drawing{}
		text.DrawRich(d1, nil, rt, core.Point{X: 10, Y: 20}, opts)
		// Expect 8 main glyphs + 1 shadow glyph + 1 icon = 10 image draw ops.
		if imgs := glyphImages(d1); len(imgs) != 10 {
			t.Fatalf("DrawRich(SDF) image draw count = %d, want 10 (8 glyphs + 1 shadow + 1 icon)", len(imgs))
		}

		// Elapsed changes wave/shake draw positions deterministically.
		optsLater := opts
		optsLater.Elapsed = 0.75
		d2 := &core.Drawing{}
		text.DrawRich(d2, nil, rt, core.Point{X: 10, Y: 20}, optsLater)
		moved := 0
		for i := range min(len(d1.Ops), len(d2.Ops)) {
			if d1.Ops[i].Kind == core.DrawImage && d2.Ops[i].Kind == core.DrawImage {
				if d1.Ops[i].X != d2.Ops[i].X || d1.Ops[i].Y != d2.Ops[i].Y {
					moved++
				}
			}
		}
		if moved < 2 {
			t.Fatalf("expected wave and shake placements to move with Elapsed, moved=%d", moved)
		}
	})

	t.Run("dynamic_sdf_font_family_and_faux_fallback", func(t *testing.T) {
		reg, bold, italic, boldItalic := newDynamicFamily(t, 48)

		markup := "[color=#33aaff]Hi[/color] [b]Bold[/b] [i]Ital[/i] [b][i]BI[/i][/b] [scale=1.4][outline=2 color=#000000][shadow=2,2 color=#000000aa]Big[/shadow][/outline][/scale] [wave]W[/wave][shake]S[/shake][icon=star]"
		rt := text.ParseRich(markup)
		opts := text.RichOptions{
			SDFFont:           reg.SDFFont(),
			SDFBoldFont:       bold.SDFFont(),
			SDFItalicFont:     italic.SDFFont(),
			SDFBoldItalicFont: boldItalic.SDFFont(),
			SDFSize:           24,
			SDFPixelScale:     2,
			Icons:             icons,
			Color:             core.RGB(0xffffff),
			Elapsed:           0.5,
			Options: text.Options{
				MaxWidth: 220,
				Align:    text.AlignCenter,
			},
		}

		lay := reg.LayoutRich(rt, opts)
		if len(lay.Placements) == 0 || !(lay.Size.Width > 0) || !(lay.Size.Height > 0) {
			t.Fatalf("DynamicSDFFont.LayoutRich produced empty layout: %+v", lay)
		}
		var sawReg, sawBold, sawItalic, sawBI, sawIcon bool
		for _, p := range lay.Placements {
			switch p.Kind {
			case text.TokenIcon:
				sawIcon = true
			case text.TokenGlyph:
				switch p.SDFFont {
				case reg.SDFFont():
					sawReg = true
				case bold.SDFFont():
					sawBold = true
				case italic.SDFFont():
					sawItalic = true
				case boldItalic.SDFFont():
					sawBI = true
				}
			}
		}
		if !sawReg || !sawBold || !sawItalic || !sawBI || !sawIcon {
			t.Fatalf("missing resolved variants: reg=%v bold=%v italic=%v bi=%v icon=%v", sawReg, sawBold, sawItalic, sawBI, sawIcon)
		}

		d := &core.Drawing{}
		text.DrawRich(d, nil, rt, core.Point{}, opts)
		if len(glyphImages(d)) < len(lay.Placements) {
			t.Fatalf("DrawRich emitted fewer images (%d) than placements (%d)", len(glyphImages(d)), len(lay.Placements))
		}

		// Verify SDFPixelScale=2 resolves higher-resolution glyph images than SDFPixelScale=1.
		opts1x := text.RichOptions{SDFFont: reg.SDFFont(), SDFSize: 24, SDFPixelScale: 1}
		opts2x := text.RichOptions{SDFFont: reg.SDFFont(), SDFSize: 24, SDFPixelScale: 2}
		d1x, d2x := &core.Drawing{}, &core.Drawing{}
		text.DrawRich(d1x, nil, text.ParseRich("A"), core.Point{}, opts1x)
		text.DrawRich(d2x, nil, text.ParseRich("A"), core.Point{}, opts2x)
		img1x, img2x := glyphImages(d1x), glyphImages(d2x)
		if len(img1x) != 1 || len(img2x) != 1 {
			t.Fatalf("unexpected image counts: 1x=%d 2x=%d", len(img1x), len(img2x))
		}
		if img2x[0].Pixels.Rect.Dx() <= img1x[0].Pixels.Rect.Dx() {
			t.Fatalf("SDFPixelScale=2 width (%d) not greater than 1x (%d)", img2x[0].Pixels.Rect.Dx(), img1x[0].Pixels.Rect.Dx())
		}

		// Without SDFBoldFont / SDFItalicFont, faux-bold and faux-italic apply cleanly.
		fauxLay := text.LayoutRichSDF(reg.SDFFont(), text.ParseRich("[b]B[/b][i]I[/i]"), text.RichOptions{SDFSize: 24})
		if len(fauxLay.Placements) != 2 || !fauxLay.Placements[0].FauxBold || !fauxLay.Placements[1].FauxItalic {
			t.Fatalf("expected faux bold/italic fallback, got %+v", fauxLay.Placements)
		}
	})
}

func TestTypewriterDrawWithSDFFontAndDynamicSDFFont(t *testing.T) {
	iconImg := makeTestIconSource(12, 12, color.RGBA{R: 50, G: 200, B: 255, A: 255})
	icons := func(name string) (text.Icon, bool) {
		if name == "gem" {
			return text.Icon{Image: iconImg, Width: 12, Height: 12}, true
		}
		return text.Icon{}, false
	}

	reg, bold, _, _ := newDynamicFamily(t, 40)
	markup := "[b]Hi[/b] [color=#ffcc00][wave]go[/wave][/color][icon=gem]"
	tw := text.NewTypewriterString(markup, 10) // 10 units/sec

	opts := text.RichOptions{
		SDFFont:     reg.SDFFont(),
		SDFBoldFont: bold.SDFFont(),
		SDFSize:     20,
		Icons:       icons,
		Color:       core.RGB(0xffffff),
	}

	// Initially 0 visible units -> draws nothing.
	d0 := &core.Drawing{}
	tw.Draw(d0, nil, core.Point{}, opts)
	if len(d0.Ops) != 0 {
		t.Fatalf("Typewriter.Draw at 0 visible emitted %d ops, want 0", len(d0.Ops))
	}

	// Reveal first 2 units ("Hi").
	tw.Update(0.25)
	if tw.VisibleCount() != 2 {
		t.Fatalf("VisibleCount = %d, want 2", tw.VisibleCount())
	}
	dPartial := &core.Drawing{}
	tw.Draw(dPartial, nil, core.Point{}, opts)
	if got := len(glyphImages(dPartial)); got != 2 {
		t.Fatalf("partial Typewriter.Draw(SDF) emitted %d images, want 2", got)
	}

	// Skip to reveal all 6 units ("H", "i", " ", "g", "o", [icon=gem]) -> 5 visible draws (space has no ink).
	tw.Skip()
	dFull := &core.Drawing{}
	tw.Draw(dFull, nil, core.Point{}, opts)
	if got := len(glyphImages(dFull)); got != 5 {
		t.Fatalf("full Typewriter.Draw(SDF) emitted %d images, want 5", got)
	}

	// DrawSDF also works directly with a pre-baked *SDFFont.
	pre := loadTestSDF(t)
	twPre := text.NewTypewriterString("[color=#00ff00]IO[/color]", 10)
	twPre.Update(0.15) // 1 unit revealed
	dPre := &core.Drawing{}
	twPre.DrawSDF(dPre, pre, core.Point{}, text.RichOptions{SDFSize: 24})
	if got := len(glyphImages(dPre)); got != 1 {
		t.Fatalf("Typewriter.DrawSDF(prebaked, 1 visible) emitted %d images, want 1", got)
	}
}

func TestRichSDFFitToBoxAndEvictionRecovery(t *testing.T) {
	// FitToBox scales SDF rich text down to fit (MaxWidth, MaxHeight).
	df, err := text.NewDynamicSDFFont(goregular.TTF, text.DynamicSDFConfig{
		GlyphSize: 48,
		Spread:    6,
		PageSize:  128,
		MaxPages:  1,
	})
	if err != nil {
		t.Fatalf("NewDynamicSDFFont: %v", err)
	}
	rt := text.ParseRich("Hello World")
	lay := text.LayoutRichSDF(df.SDFFont(), rt, text.RichOptions{
		SDFSize: 40,
		Options: text.Options{
			MaxWidth:  100,
			MaxHeight: 40,
			FitToBox:  true,
		},
	})
	if !(float32(lay.Size.Width) <= 100.5) || !(float32(lay.Size.Height) <= 40.5) {
		t.Fatalf("FitToBox SDF rich layout = %+v, exceeded 100x40", lay.Size)
	}

	// Eviction between LayoutRichSDF and DrawRichLayout recovers cleanly on DrawRichLayout.
	shortLay := text.LayoutRichSDF(df.SDFFont(), text.ParseRich("AB"), text.RichOptions{SDFSize: 24})
	// Force eviction of 'A' and 'B' from the single 128x128 page.
	df.EnsureString("CDEFGHIJKLMNOPQRSTUVWXYZ0123456789")
	if df.EvictionCount() == 0 {
		t.Fatal("expected eviction on single 128x128 page")
	}
	d := &core.Drawing{}
	text.DrawRichLayout(d, shortLay, core.Point{}, text.RichOptions{Color: core.RGB(0xffffff)})
	if got := len(glyphImages(d)); got != 2 {
		t.Fatalf("DrawRichLayout after eviction emitted %d images, want 2", got)
	}
	if !df.HasGlyph('A') || !df.HasGlyph('B') {
		t.Fatal("expected DrawRichLayout to seamlessly re-rasterize evicted glyphs")
	}

	// NaN / negative SDFSize returns empty layout and draws nothing.
	badOpts := text.RichOptions{SDFFont: df.SDFFont(), SDFSize: float32(math.NaN())}
	if bad := text.LayoutRichSDF(df.SDFFont(), rt, badOpts); len(bad.Placements) != 0 {
		t.Fatalf("NaN SDFSize produced %d placements, want 0", len(bad.Placements))
	}
}

func TestRichSDFConcurrentLockOrderAndRaceSafety(t *testing.T) {
	reg, bold, italic, _ := newDynamicFamily(t, 32)
	rt := text.ParseRich("[b]Bold[/b] [i]Italic[/i] Regular 123")

	var wg sync.WaitGroup
	for g := range 6 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for range 20 {
				var opts text.RichOptions
				// Deliberately alternate (reg, bold, italic) vs (bold, reg, italic) to prove
				// deterministic ID-ordered locking cannot deadlock.
				if id%2 == 0 {
					opts = text.RichOptions{
						SDFFont:       reg.SDFFont(),
						SDFBoldFont:   bold.SDFFont(),
						SDFItalicFont: italic.SDFFont(),
						SDFSize:       18,
					}
				} else {
					opts = text.RichOptions{
						SDFFont:       bold.SDFFont(),
						SDFBoldFont:   reg.SDFFont(),
						SDFItalicFont: italic.SDFFont(),
						SDFSize:       18,
					}
				}
				d := &core.Drawing{}
				text.DrawRich(d, nil, rt, core.Point{}, opts)
				tw := text.NewTypewriter(rt, 100)
				tw.Skip()
				tw.Draw(d, nil, core.Point{}, opts)
			}
		}(g)
	}
	wg.Wait()
}

func TestRichSDFOutlineShadowPixelsAndCrossFontTabs(t *testing.T) {
	reg, _, _, _ := newDynamicFamily(t, 48)

	// Pixel verification for [outline]: a white glyph with a red outline must produce
	// both white fill pixels and red-dominant outline pixels in its resolved glyph image.
	dOutline := &core.Drawing{}
	text.DrawRich(dOutline, nil, text.ParseRich("[outline=3 color=#ff0000]O[/outline]"), core.Point{}, text.RichOptions{
		SDFFont: reg.SDFFont(),
		SDFSize: 36,
		Color:   core.RGB(0xffffff),
	})
	olImgs := glyphImages(dOutline)
	if len(olImgs) != 1 {
		t.Fatalf("outline draw emitted %d images, want 1", len(olImgs))
	}
	var whitePx, redOutlinePx int
	pix := olImgs[0].Pixels.Pix
	for i := 0; i+3 < len(pix); i += 4 {
		r, g, b, a := pix[i], pix[i+1], pix[i+2], pix[i+3]
		if a > 200 && r > 200 && g > 200 && b > 200 {
			whitePx++
		}
		if a > 50 && r > g+80 && r > b+80 {
			redOutlinePx++
		}
	}
	if whitePx == 0 || redOutlinePx == 0 {
		t.Fatalf("expected both white fill and red outline pixels, got white=%d redOutline=%d", whitePx, redOutlinePx)
	}

	// Pixel and offset verification for [shadow]: shadow pass emits a blue-tinted glyph offset by (3, 4)
	// before the white main glyph at (0, 0).
	dShadow := &core.Drawing{}
	text.DrawRich(dShadow, nil, text.ParseRich("[shadow=3,4 color=#0000ff]O[/shadow]"), core.Point{X: 10, Y: 20}, text.RichOptions{
		SDFFont: reg.SDFFont(),
		SDFSize: 36,
		Color:   core.RGB(0xffffff),
	})
	var drawOps []core.DrawOp
	for _, op := range dShadow.Ops {
		if op.Kind == core.DrawImage {
			drawOps = append(drawOps, op)
		}
	}
	if len(drawOps) != 2 {
		t.Fatalf("shadow draw emitted %d image ops, want 2 (shadow + fill)", len(drawOps))
	}
	if !(math.Abs(float64(drawOps[0].X-drawOps[1].X-3)) <= 0.05) || !(math.Abs(float64(drawOps[0].Y-drawOps[1].Y-4)) <= 0.05) {
		t.Fatalf("shadow offset = (%v, %v), want (3, 4)", drawOps[0].X-drawOps[1].X, drawOps[0].Y-drawOps[1].Y)
	}
	shadowImgs := glyphImages(dShadow)
	if len(shadowImgs) != 2 {
		t.Fatalf("shadow draw emitted %d glyph images, want 2", len(shadowImgs))
	}
	blueShadowPx := 0
	spix := shadowImgs[0].Pixels.Pix
	for i := 0; i+3 < len(spix); i += 4 {
		if spix[i+3] > 100 && spix[i+2] > spix[i]+80 && spix[i+2] > spix[i+1]+80 {
			blueShadowPx++
		}
	}
	if blueShadowPx == 0 {
		t.Fatal("shadow glyph image contains no blue shadow pixels")
	}

	// Cross-font tab stop: regular font has never seen ' ' before, while '\t' appears inside [b].
	freshReg, freshBold, _, _ := newDynamicFamily(t, 48)
	tabLay := text.LayoutRichSDF(freshReg.SDFFont(), text.ParseRich("A[b]\tB[/b]"), text.RichOptions{
		SDFBoldFont: freshBold.SDFFont(),
		SDFSize:     24,
	})
	if !freshReg.HasGlyph(' ') {
		t.Fatal("expected base dynamic font to lazily ensure ' ' for tab stop calculation")
	}
	if len(tabLay.Placements) != 2 {
		t.Fatalf("tab placements = %d, want 2", len(tabLay.Placements))
	}
	if !(tabLay.Placements[1].X > tabLay.Placements[0].X+tabLay.Placements[0].W+5) {
		t.Fatalf("expected tab to advance 'B' past 'A': A=%+v B=%+v", tabLay.Placements[0], tabLay.Placements[1])
	}
}
