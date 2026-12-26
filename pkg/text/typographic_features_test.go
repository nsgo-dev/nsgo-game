package text

import (
	"image"
	"image/color"
	"math"
	"strings"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

// buildTypoBitmapFont creates a deterministic bitmap font covering ASCII,
// CJK characters, Arabic/RTL test letters, brackets, vertical forms, and ellipsis.
func buildTypoBitmapFont(withVerticalForms bool) *Font {
	runes := []rune{
		'A', 'B', 'C', 'D', 'E', 'F', 'G', 'H', 'I', 'J', 'K', 'L', 'M',
		'N', 'O', 'P', 'Q', 'R', 'S', 'T', 'U', 'V', 'W', 'X', 'Y', 'Z',
		'a', 'b', 'c', 'd', 'e', 'f', 'g', 'h', 'i', 'j', 'k', 'l', 'm',
		'n', 'o', 'p', 'q', 'r', 's', 't', 'u', 'v', 'w', 'x', 'y', 'z',
		'0', '1', '2', '3', '4', '5', '6', '7', '8', '9',
		'.', ',', '!', ':', '-', '…',
		'日', '本', '語', '縦', '書', 'き', '文', '字', '。', '、', '「', '」', 'ー',
		'א', 'ב', 'ג', 'ד', 'ה', 'ו',
	}
	if withVerticalForms {
		runes = append(runes, '﹁', '﹂')
	}

	cellW, cellH := 10, 14
	page := image.NewRGBA(image.Rect(0, 0, len(runes)*cellW, cellH))
	glyphs := make(map[rune]Glyph, len(runes)+1)
	glyphs[' '] = Glyph{ID: ' ', XAdvance: 6, Page: 0}

	for i, r := range runes {
		ox := i * cellW
		// Fill a solid white interior rectangle so software raster tests can sample
		// top/bottom/left/right pixels unambiguously.
		for py := 1; py < cellH-1; py++ {
			for px := 1; px < cellW-1; px++ {
				page.SetRGBA(ox+px, py, color.RGBA{R: 255, G: 255, B: 255, A: 255})
			}
		}
		adv := float32(10)
		if isCJKJustifyRune(r) {
			adv = 14
		}
		glyphs[r] = Glyph{
			ID:       r,
			Frame:    sprite.Frame{X: float32(ox), Y: 0, W: float32(cellW), H: float32(cellH)},
			XOffset:  0,
			YOffset:  2,
			XAdvance: adv,
			Page:     0,
		}
	}

	return &Font{
		Face:       "TypoTest",
		Size:       16,
		LineHeight: 18,
		Base:       14,
		Pages: map[int]*sprite.Atlas{
			0: {Image: core.ImageSource{Pixels: page}},
		},
		Glyphs: glyphs,
	}
}

func buildTypoSDFFont() *SDFFont {
	runes := []rune{'A', 'B', 'C', 'D', 'E', 'H', 'U', '!', '…', '日', '本', '語', '「', '」'}
	pad := 6
	cellW, cellH := 12+2*pad, 16+2*pad
	atlasW := len(runes) * cellW
	atlasH := cellH
	alpha := make([]byte, atlasW*atlasH)
	glyphs := make(map[rune]Glyph, len(runes)+1)
	glyphs[' '] = Glyph{ID: ' ', XAdvance: 8, Page: 0}

	for i, r := range runes {
		ox := i * cellW
		for py := pad; py < cellH-pad; py++ {
			for px := pad; px < cellW-pad; px++ {
				alpha[py*atlasW+ox+px] = 255
			}
		}
		adv := float32(14)
		if isCJKJustifyRune(r) {
			adv = 18
		}
		glyphs[r] = Glyph{
			ID:       r,
			Frame:    sprite.Frame{X: float32(ox), Y: 0, W: float32(cellW), H: float32(cellH)},
			XOffset:  -float32(pad),
			YOffset:  -float32(pad) + 2,
			XAdvance: adv,
			Page:     0,
		}
	}
	spread := 6
	sdfPix := GenerateSDF(alpha, atlasW, atlasH, spread)
	return &SDFFont{
		Face:          "TypoSDF",
		Size:          20,
		LineHeight:    24,
		Base:          18,
		Field:         FieldSDF,
		DistanceRange: float32(spread * 2),
		Glyphs:        glyphs,
		pages: map[int]*fieldPage{
			0: {w: atlasW, h: atlasH, channels: 1, pix: sdfPix},
		},
	}
}

// newHeadlessPlatformDrawing returns a zero Drawing backed by NSGo's
// deterministic headless text engine.
func newHeadlessPlatformDrawing() *core.Drawing {
	return &core.Drawing{}
}

func TestAlignJustifyBMFontSDFPlatformAndRich(t *testing.T) {
	f := buildTypoBitmapFont(false)

	t.Run("BMFont flushes non-final wrapped lines and keeps final line at AlignStart", func(t *testing.T) {
		// "AA BB CC DD": each word is 20px, space is 6px.
		// Line 0: "AA BB CC" = 20+6+20+6+20 = 72px <= 90px. "DD" wraps to line 1 (20px).
		opts := Options{MaxWidth: 90, Align: AlignJustify}
		pls := f.Layout("AA BB CC DD", 10, 0, opts)
		var line0, line1 []GlyphPlacement
		for _, p := range pls {
			if p.Line == 0 {
				line0 = append(line0, p)
			} else if p.Line == 1 {
				line1 = append(line1, p)
			}
		}
		if len(line0) != 6 || len(line1) != 2 {
			t.Fatalf("unexpected line counts: line0=%d line1=%d", len(line0), len(line1))
		}
		if !(math.Abs(float64(line0[0].X-10)) <= 1e-3) {
			t.Fatalf("line0 left edge = %v, want 10", line0[0].X)
		}
		last0Right := line0[len(line0)-1].X + line0[len(line0)-1].Glyph.XAdvance
		if !(math.Abs(float64(last0Right-100)) <= 1e-3) {
			t.Fatalf("line0 right edge = %v, want 100 (x+MaxWidth)", last0Right)
		}
		// Final line must NOT stretch; left-aligned at x=10 with natural width 20.
		if !(math.Abs(float64(line1[0].X-10)) <= 1e-3) {
			t.Fatalf("line1 left edge = %v, want 10", line1[0].X)
		}
		last1Right := line1[len(line1)-1].X + line1[len(line1)-1].Glyph.XAdvance
		if !(math.Abs(float64(last1Right-30)) <= 1e-3) {
			t.Fatalf("line1 right edge = %v, want 30 (unjustified)", last1Right)
		}
		// Measure reports MaxWidth because line 0 is justified to MaxWidth.
		sz := f.Measure("AA BB CC DD", opts)
		if !(math.Abs(float64(sz.Width-90)) <= 1e-3) {
			t.Fatalf("Measure width = %v, want 90", sz.Width)
		}
	})

	t.Run("single-line and explicit newline lines do not justify", func(t *testing.T) {
		opts := Options{MaxWidth: 120, Align: AlignJustify}
		pls := f.Layout("AA BB\nCC DD", 0, 0, opts)
		// Neither line is soft-wrapped, so both stay at natural width (46).
		var maxR float32
		for _, p := range pls {
			if r := p.X + p.Glyph.XAdvance; math.IsNaN(float64(r)) || r > maxR {
				maxR = r
			}
		}
		if !(math.Abs(float64(maxR-46)) <= 1e-3) {
			t.Fatalf("explicit-newline max right = %v, want 46 (unjustified)", maxR)
		}
	})

	t.Run("spaceless CJK wrapped line justifies across inter-character gaps", func(t *testing.T) {
		// Each CJK glyph advance = 14. MaxWidth = 50 fits 3 glyphs (42px) on line 0,
		// leaving 8px distributed across 2 gaps (4px each), and 2 glyphs on line 1 (28px).
		opts := Options{MaxWidth: 50, Align: AlignJustify}
		pls := f.Layout("日本語縦書", 0, 0, opts)
		var l0, l1 []GlyphPlacement
		for _, p := range pls {
			if p.Line == 0 {
				l0 = append(l0, p)
			} else {
				l1 = append(l1, p)
			}
		}
		if len(l0) != 3 || len(l1) != 2 {
			t.Fatalf("unexpected CJK line counts: l0=%d l1=%d", len(l0), len(l1))
		}
		// l0 positions: 0, 18, 36; right edge = 36 + 14 = 50!
		if !(math.Abs(float64(l0[0].X-0)) <= 1e-3) || !(math.Abs(float64(l0[1].X-18)) <= 1e-3) || !(math.Abs(float64(l0[2].X-36)) <= 1e-3) {
			t.Fatalf("l0 X positions = [%v %v %v], want [0 18 36]", l0[0].X, l0[1].X, l0[2].X)
		}
		// Final line l1 stays unjustified: 0, 14.
		if !(math.Abs(float64(l1[0].X-0)) <= 1e-3) || !(math.Abs(float64(l1[1].X-14)) <= 1e-3) {
			t.Fatalf("l1 X positions = [%v %v], want [0 14]", l1[0].X, l1[1].X)
		}
	})

	t.Run("RTL paragraph justifies wrapped line and aligns final line right", func(t *testing.T) {
		// "אב גד הו" -> 20+6+20 = 46 fits in 60, "הו" wraps to line 1.
		opts := Options{MaxWidth: 60, Align: AlignJustify, Direction: DirectionRTL}
		pls := f.Layout("אב גד הו", 0, 0, opts)
		var l0, l1 []GlyphPlacement
		for _, p := range pls {
			if p.Line == 0 {
				l0 = append(l0, p)
			} else {
				l1 = append(l1, p)
			}
		}
		if len(l0) != 4 || len(l1) != 2 {
			t.Fatalf("unexpected RTL line counts: l0=%d l1=%d", len(l0), len(l1))
		}
		// Line 0 spans [0, 60].
		if !(math.Abs(float64(l0[0].X-0)) <= 1e-3) {
			t.Fatalf("RTL l0 left = %v, want 0", l0[0].X)
		}
		l0Right := l0[len(l0)-1].X + l0[len(l0)-1].Glyph.XAdvance
		if !(math.Abs(float64(l0Right-60)) <= 1e-3) {
			t.Fatalf("RTL l0 right = %v, want 60", l0Right)
		}
		// Final RTL line aligns to AlignStart == AlignRight: [40, 60].
		if !(math.Abs(float64(l1[0].X-40)) <= 1e-3) {
			t.Fatalf("RTL final line left = %v, want 40", l1[0].X)
		}
	})

	t.Run("SDF justify matches box width", func(t *testing.T) {
		sf := buildTypoSDFFont()
		// A/B/C/D advance = 14, space = 8. "AA BB" = 28+8+28 = 64 <= 80; "CC" wraps.
		pls := sf.Layout("AA BB CC", 0, 0, SDFOptions{MaxWidth: 80, Align: AlignJustify})
		var l0 []GlyphPlacement
		for _, p := range pls {
			if p.Line == 0 {
				l0 = append(l0, p)
			}
		}
		if len(l0) != 4 {
			t.Fatalf("SDF l0 glyphs = %d, want 4", len(l0))
		}
		// Check last glyph pen end is 80 (p.X - g.XOffset + g.XAdvance == 80).
		last := l0[len(l0)-1]
		endX := last.X - last.Glyph.XOffset + last.Glyph.XAdvance
		if !(math.Abs(float64(endX-80)) <= 1e-3) {
			t.Fatalf("SDF l0 endX = %v, want 80", endX)
		}
	})

	t.Run("DrawPlatform justifies wrapped line with spaced FillText segments", func(t *testing.T) {
		d := newHeadlessPlatformDrawing()
		style := PlatformStyle{
			Font:     core.Font{Size: 10},
			MaxWidth: 60,
			Align:    AlignJustify,
		}
		// In headless engine (size 10 -> 6pt/char): "AA BB CC" = 8*6 = 48 <= 60; "DD" wraps.
		DrawPlatform(d, "AA BB CC DD", 5, 10, style)
		var line0Ops, line1Ops []core.DrawOp
		for _, op := range d.Ops {
			if op.Kind == core.DrawFillText {
				if math.Abs(float64(op.Y-10)) < 1e-3 {
					line0Ops = append(line0Ops, op)
				} else {
					line1Ops = append(line1Ops, op)
				}
			}
		}
		if len(line0Ops) != 3 {
			t.Fatalf("expected 3 justified word draws on line 0, got %d (%+v)", len(line0Ops), line0Ops)
		}
		if !(math.Abs(float64(line0Ops[0].X-5)) <= 1e-3) {
			t.Fatalf("first word X = %v, want 5", line0Ops[0].X)
		}
		lastWordRight := line0Ops[2].X + d.MeasureText(d.OpText(&line0Ops[2]), style.Font)
		if !(math.Abs(float64(lastWordRight-65)) <= 1e-3) {
			t.Fatalf("last word right = %v, want 65 (5+60)", lastWordRight)
		}
		if len(line1Ops) != 1 || !(math.Abs(float64(line1Ops[0].X-5)) <= 1e-3) {
			t.Fatalf("final line should draw single unjustified segment at x=5, got %+v", line1Ops)
		}
	})

	t.Run("RichText justify and hit-testing match justified positions", func(t *testing.T) {
		rt := ParseRich("[justify]AA [link=mid]BB[/link] CC DD[/justify]")
		layout := LayoutRich(f, rt, RichOptions{Options: Options{MaxWidth: 90}})
		if len(layout.Lines) != 2 {
			t.Fatalf("rich lines = %d, want 2", len(layout.Lines))
		}
		if !(math.Abs(float64(layout.Lines[0].Width-90)) <= 1e-3) {
			t.Fatalf("rich line 0 width = %v, want 90", layout.Lines[0].Width)
		}
		if !(math.Abs(float64(layout.Lines[1].Width-20)) <= 1e-3) {
			t.Fatalf("rich line 1 width = %v, want 20", layout.Lines[1].Width)
		}
		// Link "BB" should be shifted to the justified middle position and LinkAt must hit it there.
		lb := layout.LinkBounds(0)
		if len(lb) != 1 {
			t.Fatalf("link bounds = %+v, want 1 rect", lb)
		}
		// Left word "AA" ends at 20; extra 18px / 2 spaces = +9px per space -> space is 15px -> "BB" starts at 35!
		if !(math.Abs(float64(lb[0].Origin.X-35)) <= 1e-3) {
			t.Fatalf("justified link X = %v, want 35", lb[0].Origin.X)
		}
		idx, ok := layout.LinkAt(core.Point{X: 40, Y: 5})
		if !ok || idx != 0 {
			t.Fatalf("LinkAt(40, 5) = (%d, %v), want (0, true)", idx, ok)
		}
		// Platform rich layout should also justify line 0 and align hit-test cells.
		d := newHeadlessPlatformDrawing()
		pl := LayoutRichPlatform(d, rt, PlatformStyle{Font: core.Font{Size: 10}, MaxWidth: 60}, RichOptions{})
		if len(pl.Lines) != 2 || !(math.Abs(float64(pl.Lines[0].Width-60)) <= 1e-3) {
			t.Fatalf("platform rich lines = %+v, want line 0 width 60", pl.Lines)
		}
		plLinks := pl.LinkBounds(0)
		if len(plLinks) != 1 {
			t.Fatalf("platform rich link bounds = %+v", plLinks)
		}
		if pIdx, ok := pl.LinkAt(core.Point{X: plLinks[0].Origin.X + 2, Y: plLinks[0].Origin.Y + 2}); !ok || pIdx != 0 {
			t.Fatalf("platform LinkAt inside justified link failed: (%d, %v)", pIdx, ok)
		}
	})
}

func TestFitToBoxAutoShrinkAndOverrunFallback(t *testing.T) {
	f := buildTypoBitmapFont(false)

	t.Run("BMFont shrinks deterministically within [MinScale, Scale] and fits box", func(t *testing.T) {
		// "ABCDEFGHIJ" is 100px wide, 18px tall at scale 1.
		// Target box: 50x20, WrapNone -> should shrink to scale 0.5 (width ~50).
		opts := Options{
			MaxWidth:  50,
			MaxHeight: 20,
			Wrap:      WrapNone,
			FitToBox:  true,
			MinScale:  0.25,
		}
		sz1 := f.Measure("ABCDEFGHIJ", opts)
		sz2 := f.Measure("ABCDEFGHIJ", opts)
		if sz1 != sz2 {
			t.Fatalf("non-deterministic FitToBox measure: %+v vs %+v", sz1, sz2)
		}
		if !(float32(sz1.Width) <= 50+1e-2) || !(float32(sz1.Width) >= 48) {
			t.Fatalf("fitted width = %v, want in [48, 50]", sz1.Width)
		}
		if !(float32(sz1.Height) <= 20+1e-2) {
			t.Fatalf("fitted height = %v, want <= 20", sz1.Height)
		}
	})

	t.Run("BMFont falls back to OverrunEllipsis at MinScale when still overflowing", func(t *testing.T) {
		// 10 chars = 100px at scale 1, 50px at MinScale 0.5 -> still > MaxWidth 30!
		opts := Options{
			MaxWidth:  30,
			MaxHeight: 20,
			Wrap:      WrapNone,
			FitToBox:  true,
			MinScale:  0.5,
			Overrun:   OverrunEllipsis,
		}
		pls := f.Layout("ABCDEFGHIJ", 0, 0, opts)
		if len(pls) == 0 {
			t.Fatal("expected truncated placements with ellipsis")
		}
		if pls[len(pls)-1].Rune != '…' {
			t.Fatalf("last rune = %q, want '…' overrun fallback at MinScale", pls[len(pls)-1].Rune)
		}
		// Scale at MinScale=0.5 makes glyph W = 10 * 0.5 = 5.
		if !(math.Abs(float64(pls[0].W-5)) <= 1e-3) {
			t.Fatalf("glyph W = %v, want 5 at MinScale 0.5", pls[0].W)
		}
	})

	t.Run("FitToBox guards invalid MinScale, NaN/Inf, and unbounded box", func(t *testing.T) {
		nan := float32(math.NaN())
		inf := float32(math.Inf(1))
		// Unbounded box: no shrink.
		if sz := f.Measure("ABCDE", Options{FitToBox: true}); float32(sz.Width) != 50 {
			t.Fatalf("unbounded FitToBox width = %v, want 50", sz.Width)
		}
		// MinScale > Scale clamps to Scale (no shrink).
		if sz := f.Measure("ABCDE", Options{MaxWidth: 20, Wrap: WrapNone, FitToBox: true, Scale: 1, MinScale: 2}); float32(sz.Width) != 50 {
			t.Fatalf("MinScale > Scale width = %v, want 50", sz.Width)
		}
		// MinScale <= 0 or NaN uses default 0.1 floor and still shrinks to fit.
		if sz := f.Measure("ABCDE", Options{MaxWidth: 25, Wrap: WrapNone, FitToBox: true, MinScale: -1}); !(float32(sz.Width) <= 25+1e-2) {
			t.Fatalf("MinScale <= 0 width = %v, want <= 25", sz.Width)
		}
		if sz := f.Measure("ABCDE", Options{MaxWidth: 25, Wrap: WrapNone, FitToBox: true, MinScale: nan}); !(float32(sz.Width) <= 25+1e-2) {
			t.Fatalf("MinScale NaN width = %v, want <= 25", sz.Width)
		}
		// NaN/Inf MaxWidth/MaxHeight treated as unbounded (no panic, no NaN size).
		sz := f.Measure("ABCDE", Options{MaxWidth: nan, MaxHeight: inf, FitToBox: true})
		if math.IsNaN(float64(sz.Width)) || float32(sz.Width) != 50 {
			t.Fatalf("NaN/Inf box width = %v, want 50", sz.Width)
		}
	})

	t.Run("SDF, Platform, and Rich FitToBox shrink to fit", func(t *testing.T) {
		sf := buildTypoSDFFont()
		sdfSz := sf.Measure("ABCDEF", SDFOptions{MaxWidth: 42, Wrap: WrapNone, FitToBox: true, MinScale: 0.25})
		if !(float32(sdfSz.Width) <= 42+1e-2) || !(float32(sdfSz.Width) > 0) {
			t.Fatalf("SDF FitToBox width = %v, want in (0, 42]", sdfSz.Width)
		}

		d := newHeadlessPlatformDrawing()
		pStyle := PlatformStyle{
			Font:      core.Font{Size: 20},
			MaxWidth:  80,
			MaxHeight: 20,
			Wrap:      WrapNone,
			FitToBox:  true,
			MinScale:  0.25,
		}
		pSz := MeasurePlatform(d, "Hello World Long Button", pStyle)
		if !(float32(pSz.Width) <= 80+1e-2) || !(float32(pSz.Height) <= 20+1e-2) {
			t.Fatalf("Platform FitToBox size = %+v, want <= (80, 20)", pSz)
		}
		DrawPlatform(d, "Hello World Long Button", 0, 0, pStyle)
		foundShrunk := false
		for _, op := range d.Ops {
			if op.Kind == core.DrawFillText && d.OpFont(&op).Size < 20 && d.OpFont(&op).Size >= 5 {
				foundShrunk = true
			}
		}
		if !foundShrunk {
			t.Fatal("DrawPlatform did not shrink font size under FitToBox")
		}

		rt := ParseRich("AA BB CC DD EE FF GG HH")
		rl := LayoutRich(f, rt, RichOptions{Options: Options{MaxWidth: 60, MaxHeight: 28, FitToBox: true, MinScale: 0.25}})
		if !(float32(rl.Size.Width) <= 60+1e-2) || !(float32(rl.Size.Height) <= 28+1e-2) {
			t.Fatalf("Rich FitToBox size = %+v, want <= (60, 28)", rl.Size)
		}

		pl := LayoutRichPlatform(d, rt, PlatformStyle{Font: core.Font{Size: 20}, MaxWidth: 80, MaxHeight: 30, FitToBox: true, MinScale: 0.25}, RichOptions{})
		if !(float32(pl.Size.Width) <= 80+1e-2) || !(float32(pl.Size.Height) <= 30+1e-2) {
			t.Fatalf("RichPlatform FitToBox size = %+v, want <= (80, 30)", pl.Size)
		}
	})
}

func TestTabStopsAcrossAllBackends(t *testing.T) {
	f := buildTypoBitmapFont(false)

	t.Run("BMFont explicit TabStops and repeating TabWidth", func(t *testing.T) {
		// "A\tB\tC" with TabStops {40, 90} and TabWidth 50:
		// 'A' at 0 (adv 10) -> '\t' jumps to 40 -> 'B' at 40 (adv 10, pen 50) -> '\t' jumps to 90 -> 'C' at 90 (end 100).
		opts := Options{TabStops: []float32{90, 40}, TabWidth: 50}
		pls := f.Layout("A\tB\tC", 0, 0, opts)
		if len(pls) != 3 {
			t.Fatalf("placements = %d, want 3", len(pls))
		}
		if pls[0].X != 0 || pls[1].X != 40 || pls[2].X != 90 {
			t.Fatalf("tab positions = [%v %v %v], want [0 40 90]", pls[0].X, pls[1].X, pls[2].X)
		}
		sz := f.Measure("A\tB\tC", opts)
		if float32(sz.Width) != 100 {
			t.Fatalf("Measure width = %v, want 100", sz.Width)
		}
		// Default tab stop when neither TabWidth nor TabStops set: 4 * spaceAdv (4 * 6 = 24).
		defPls := f.Layout("A\tB", 0, 0, Options{})
		if len(defPls) != 2 || defPls[1].X != 24 {
			t.Fatalf("default tab position = %+v, want B at X=24", defPls)
		}
		// Wrapping honors tab width: "A\tBBBB" with TabWidth 40 = 40 + 40 = 80 > MaxWidth 60 wraps "BBBB".
		wrapPls := f.Layout("A\tBBBB", 0, 0, Options{MaxWidth: 60, TabWidth: 40})
		if len(wrapPls) != 5 || wrapPls[1].Line != 1 {
			t.Fatalf("expected BBBB to wrap to line 1 due to tab width, got %+v", wrapPls)
		}
	})

	t.Run("Platform tabs measure and draw segments at tab stops", func(t *testing.T) {
		d := newHeadlessPlatformDrawing()
		style := PlatformStyle{
			Font:     core.Font{Size: 10},
			TabStops: []float32{50, 120},
		}
		// "HP"=12 -> tab to 50 -> "100"=18 (pen 68) -> tab to 120 -> "MAX"=18 -> total 138.
		wantW := 120 + d.MeasureText("MAX", style.Font)
		sz := MeasurePlatform(d, "HP\t100\tMAX", style)
		if !(math.Abs(float64(float32(sz.Width)-wantW)) <= 1e-3) {
			t.Fatalf("MeasurePlatform tab width = %v, want %v", sz.Width, wantW)
		}
		DrawPlatform(d, "HP\t100\tMAX", 10, 20, style)
		var xs []float32
		for _, op := range d.Ops {
			if op.Kind == core.DrawFillText {
				xs = append(xs, op.X)
			}
		}
		if len(xs) != 3 || !(math.Abs(float64(xs[0]-10)) <= 1e-3) || !(math.Abs(float64(xs[1]-60)) <= 1e-3) || !(math.Abs(float64(xs[2]-130)) <= 1e-3) {
			t.Fatalf("DrawPlatform tab segment Xs = %v, want [10 60 130]", xs)
		}
	})

	t.Run("Rich bitmap and platform tab stops with hit-testing", func(t *testing.T) {
		rt := ParseRich("A\tB")
		rl := LayoutRich(f, rt, RichOptions{Options: Options{TabWidth: 40}})
		if len(rl.Placements) != 2 || rl.Placements[1].X != 40 {
			t.Fatalf("Rich bitmap tab placements = %+v, want B at X=40", rl.Placements)
		}
		// Clicking inside the tab region (x=25) maps to the tab rune offset 1.
		if off, ok := rl.GlyphAt(core.Point{X: 25, Y: 5}); !ok || off != 1 {
			t.Fatalf("GlyphAt inside tab = (%d, %v), want (1, true)", off, ok)
		}
		if off, ok := rl.GlyphAt(core.Point{X: 45, Y: 5}); !ok || off != 2 {
			t.Fatalf("GlyphAt on B after tab = (%d, %v), want (2, true)", off, ok)
		}

		d := newHeadlessPlatformDrawing()
		pl := LayoutRichPlatform(d, rt, PlatformStyle{Font: core.Font{Size: 10}, Baseline: core.BaselineTop, TabWidth: 40}, RichOptions{})
		if len(pl.Placements) != 2 || !(math.Abs(float64(pl.Placements[1].X-40)) <= 1e-3) {
			t.Fatalf("Rich platform tab placements = %+v, want B at X=40", pl.Placements)
		}
		if off, ok := pl.GlyphAt(core.Point{X: 25, Y: 5}); !ok || off != 1 {
			t.Fatalf("Platform Rich GlyphAt inside tab = (%d, %v), want (1, true)", off, ok)
		}
		if off, ok := pl.GlyphAt(core.Point{X: 42, Y: 5}); !ok || off != 2 {
			t.Fatalf("Platform Rich GlyphAt on B after tab = (%d, %v), want (2, true)", off, ok)
		}
	})
}

func TestTextGradientSamplingAndRendering(t *testing.T) {
	t.Run("Sample clamping, sorting, and premultiplied-alpha safety", func(t *testing.T) {
		red := core.RGB(0xff0000)
		blue := core.RGB(0x0000ff)
		// Unsorted stops; caller slice must not be mutated.
		stops := []GradientStop{{Offset: 1, Color: blue}, {Offset: 0, Color: red}}
		g := &TextGradient{Stops: stops}
		if g.Sample(-0.5) != red || g.Sample(0) != red {
			t.Fatalf("Sample(0) = %#x, want red %#x", g.Sample(0), red)
		}
		if g.Sample(1.5) != blue || g.Sample(1) != blue {
			t.Fatalf("Sample(1) = %#x, want blue %#x", g.Sample(1), blue)
		}
		if stops[0].Offset != 1 {
			t.Fatal("Sample mutated caller's Stops slice")
		}
		if g.Sample(float32(math.NaN())) != red {
			t.Fatalf("Sample(NaN) = %#x, want red", g.Sample(float32(math.NaN())))
		}
		// Premultiplied-alpha fade from opaque red to transparent must keep pure red RGB (no dark fringe).
		fade := VerticalGradient(red, core.Transparent)
		mid := fade.Sample(0.5)
		r, gr, b, a := mid.Components()
		if !(r >= 0.95) || !(gr <= 0.05) || !(b <= 0.05) || !(a >= 0.45) || !(a <= 0.55) {
			t.Fatalf("fade Sample(0.5) = (r=%.2f g=%.2f b=%.2f a=%.2f), want pure red at 50%% alpha", r, gr, b, a)
		}
	})

	t.Run("BMFont vertical and horizontal gradient software render", func(t *testing.T) {
		f := buildTypoBitmapFont(false)
		red := core.RGB(0xff0000)
		blue := core.RGB(0x0000ff)

		// Vertical gradient: top row of glyph is red, bottom row is blue.
		dVert := &core.Drawing{}
		f.Draw(dVert, "ABCD", 4, 4, Options{Gradient: VerticalGradient(red, blue)})
		imgVert := gametest.RenderOps(64, 32, dVert, gametest.RenderOptions{})
		topPx := imgVert.RGBAAt(8, 8)
		botPx := imgVert.RGBAAt(8, 17)
		if topPx.A == 0 || botPx.A == 0 {
			t.Fatalf("expected opaque glyph pixels, got top=%+v bot=%+v", topPx, botPx)
		}
		if topPx.R <= topPx.B {
			t.Fatalf("vertical gradient top pixel should be reddish, got %+v", topPx)
		}
		if botPx.B <= botPx.R {
			t.Fatalf("vertical gradient bottom pixel should be bluish, got %+v", botPx)
		}
		// Verify premultiplied invariant R,G,B <= A across entire image.
		for y := 0; y < imgVert.Bounds().Dy(); y++ {
			for x := 0; x < imgVert.Bounds().Dx(); x++ {
				px := imgVert.RGBAAt(x, y)
				if px.R > px.A || px.G > px.A || px.B > px.A {
					t.Fatalf("invalid premultiplied pixel at (%d,%d): %+v", x, y, px)
				}
			}
		}

		// Horizontal gradient: left glyph is red, right glyph is blue.
		dHoriz := &core.Drawing{}
		f.Draw(dHoriz, "ABCD", 4, 4, Options{Gradient: HorizontalGradient(red, blue)})
		imgHoriz := gametest.RenderOps(64, 32, dHoriz, gametest.RenderOptions{})
		leftPx := imgHoriz.RGBAAt(8, 12)
		rightPx := imgHoriz.RGBAAt(38, 12)
		if leftPx.R <= leftPx.B || rightPx.B <= rightPx.R {
			t.Fatalf("horizontal gradient pixels left=%+v right=%+v, want red->blue", leftPx, rightPx)
		}
	})

	t.Run("SDFFont gradient software render over outline", func(t *testing.T) {
		sf := buildTypoSDFFont()
		d := &core.Drawing{}
		sf.Draw(d, "AB", 10, 10, SDFOptions{
			Gradient:     VerticalGradient(core.RGB(0xff0000), core.RGB(0x00ff00)),
			Outline:      0.1,
			OutlineColor: core.RGB(0x000000),
		})
		img := gametest.RenderOps(64, 48, d, gametest.RenderOptions{})
		topPx := img.RGBAAt(16, 15)
		botPx := img.RGBAAt(16, 25)
		if topPx.A == 0 || botPx.A == 0 {
			t.Fatalf("expected opaque SDF gradient pixels, got top=%+v bot=%+v", topPx, botPx)
		}
		if topPx.R <= topPx.G || botPx.G <= botPx.R {
			t.Fatalf("SDF vertical gradient top=%+v bot=%+v, want red->green", topPx, botPx)
		}
		if count, _ := sf.CachedGlyphs(); count == 0 {
			t.Fatal("expected SDF gradient glyphs to be cached")
		}
	})

	t.Run("DrawPlatform and Rich text emit gradient fills", func(t *testing.T) {
		d := newHeadlessPlatformDrawing()
		grad := VerticalGradient(core.RGB(0xffcc00), core.RGB(0xff3300))
		DrawPlatform(d, "SCORE 9999", 10, 20, PlatformStyle{
			Font:     core.Font{Size: 16},
			Gradient: grad,
		})
		hasGradOp := false
		for _, op := range d.Ops {
			if op.Kind == core.DrawFillGradient && d.OpGradient(&op) != nil && len(d.OpGradient(&op).Stops) == 2 {
				hasGradOp = true
				break
			}
		}
		if !hasGradOp {
			t.Fatal("DrawPlatform did not record DrawFillGradient op")
		}

		// Rich bitmap gradient preserves explicit [color=...] override.
		f := buildTypoBitmapFont(false)
		rt := ParseRich("A[color=#00ff00]B[/color]")
		dRich := &core.Drawing{}
		DrawRich(dRich, f, rt, core.Point{X: 4, Y: 4}, RichOptions{
			Options: Options{Gradient: VerticalGradient(core.RGB(0xff0000), core.RGB(0x0000ff))},
		})
		imgRich := gametest.RenderOps(40, 24, dRich, gametest.RenderOptions{})
		aTop := imgRich.RGBAAt(8, 8)
		bMid := imgRich.RGBAAt(18, 12)
		if aTop.R <= aTop.B {
			t.Fatalf("rich gradient default token A top pixel = %+v, want reddish", aTop)
		}
		if bMid.G <= bMid.R || bMid.G <= bMid.B {
			t.Fatalf("rich explicit [color=#00ff00] token B pixel = %+v, want green", bMid)
		}

		// Rich platform gradient records DrawFillGradient.
		dRichPlat := newHeadlessPlatformDrawing()
		DrawRichPlatform(dRichPlat, rt, core.Point{X: 4, Y: 4}, PlatformStyle{
			Font:     core.Font{Size: 14},
			Gradient: grad,
		}, RichOptions{})
		foundRichGrad := false
		for _, op := range dRichPlat.Ops {
			if op.Kind == core.DrawFillGradient {
				foundRichGrad = true
				break
			}
		}
		if !foundRichGrad {
			t.Fatal("DrawRichPlatform did not record DrawFillGradient op")
		}
	})
}

func TestVerticalCJKLayoutAcrossBackends(t *testing.T) {
	t.Run("WritingMode String and ParseWritingMode", func(t *testing.T) {
		if WritingHorizontal.String() != "horizontal" || WritingVerticalRL.String() != "vertical_rl" {
			t.Fatalf("unexpected WritingMode strings: %q, %q", WritingHorizontal.String(), WritingVerticalRL.String())
		}
		if m, ok := ParseWritingMode("vertical_rl"); !ok || m != WritingVerticalRL {
			t.Fatalf("ParseWritingMode(vertical_rl) = (%v, %v)", m, ok)
		}
		if _, ok := ParseWritingMode("invalid"); ok {
			t.Fatal("expected ParseWritingMode(invalid) to fail")
		}
	})

	t.Run("BMFont top-to-bottom right-to-left columns, wrapping, and punctuation rotation", func(t *testing.T) {
		// Font without vertical forms: brackets should set Rotated=true.
		fNoVF := buildTypoBitmapFont(false)
		// LineHeight = 18 => each char takes 18px vertically.
		// "「日本語」縦書き" with MaxHeight = 56 fits 3 chars per column (54 <= 56).
		opts := Options{
			WritingMode: WritingVerticalRL,
			MaxHeight:   56,
			LineSpacing: 4,
		}
		pls := fNoVF.Layout("「日本語」縦書き", 10, 20, opts)
		if len(pls) != 8 {
			t.Fatalf("vertical placements = %d, want 8", len(pls))
		}
		// Column 0 must be rightmost (larger X than column 1, which is larger than column 2).
		colX := map[int]float32{}
		colYs := map[int][]float32{}
		for _, p := range pls {
			colX[p.Line] = p.X
			colYs[p.Line] = append(colYs[p.Line], p.Y)
		}
		if len(colX) < 2 {
			t.Fatalf("expected wrapped columns, got %d", len(colX))
		}
		if !(colX[0] > colX[1]) {
			t.Fatalf("column 0 X (%v) must be > column 1 X (%v) in vertical-rl", colX[0], colX[1])
		}
		for ci, ys := range colYs {
			for i := 1; i < len(ys); i++ {
				if !(ys[i] > ys[i-1]) {
					t.Fatalf("column %d Y not strictly increasing: %v", ci, ys)
				}
			}
		}
		// Bracket '「' has no vertical form in fNoVF => Rotated must be true.
		if !pls[0].Rotated {
			t.Fatalf("expected '「' to have Rotated=true when font lacks vertical form")
		}
		// Font WITH vertical forms substitutes '﹁' upright (Rotated=false).
		fVF := buildTypoBitmapFont(true)
		plsVF := fVF.Layout("「日」", 0, 0, Options{WritingMode: WritingVerticalRL})
		if plsVF[0].Rune != '﹁' || plsVF[0].Rotated {
			t.Fatalf("expected vertical form '﹁' upright, got rune=%q rotated=%v", plsVF[0].Rune, plsVF[0].Rotated)
		}
		// Measure agrees with column layout dimensions.
		sz := fNoVF.Measure("日本語\n縦書き", Options{WritingMode: WritingVerticalRL, LineSpacing: 4})
		// 2 columns of width 18 + 4 spacing = 40 width; 3 chars * 18 = 54 height.
		if float32(sz.Width) != 40 || float32(sz.Height) != 54 {
			t.Fatalf("vertical Measure = %+v, want {40 54}", sz)
		}
		// Software render produces non-empty pixels.
		d := &core.Drawing{}
		fNoVF.Draw(d, "「日本語」", 10, 10, Options{WritingMode: WritingVerticalRL})
		img := gametest.RenderOps(48, 120, d, gametest.RenderOptions{})
		nonZero := 0
		for i := 3; i < len(img.Pix); i += 4 {
			if img.Pix[i] > 0 {
				nonZero++
			}
		}
		if nonZero == 0 {
			t.Fatal("vertical BMFont draw produced no visible pixels")
		}
	})

	t.Run("SDFFont vertical layout renders rotated brackets and upright CJK", func(t *testing.T) {
		sf := buildTypoSDFFont()
		d := &core.Drawing{}
		sf.Draw(d, "「日本語」", 8, 8, SDFOptions{WritingMode: WritingVerticalRL, Color: core.RGB(0xffffff)})
		img := gametest.RenderOps(48, 160, d, gametest.RenderOptions{})
		nonZero := 0
		for i := 3; i < len(img.Pix); i += 4 {
			if img.Pix[i] > 0 {
				nonZero++
			}
		}
		if nonZero == 0 {
			t.Fatal("vertical SDFFont draw produced no visible pixels")
		}
	})

	t.Run("Platform vertical CJK layout measures, wraps right-to-left, and rotates brackets", func(t *testing.T) {
		d := newHeadlessPlatformDrawing()
		style := PlatformStyle{
			Font:        core.Font{Size: 16},
			WritingMode: WritingVerticalRL,
			MaxHeight:   65,
			LineSpacing: 5,
		}
		sz := MeasurePlatform(d, "「日本語」縦書き", style)
		if !(float32(sz.Width) > 16) || !(float32(sz.Height) <= 65) {
			t.Fatalf("MeasurePlatform vertical size = %+v", sz)
		}
		DrawPlatform(d, "「日本語」\n縦書き", 10, 10, style)
		sawRotate := false
		var colXs []float32
		for _, op := range d.Ops {
			if op.Kind == core.DrawRotate {
				sawRotate = true
			}
			if op.Kind == core.DrawFillText && (d.OpText(&op) == "日" || d.OpText(&op) == "縦") {
				colXs = append(colXs, op.X)
			}
		}
		if !sawRotate {
			t.Fatal("expected DrawPlatform vertical CJK to rotate '「'/'」' brackets")
		}
		if len(colXs) != 2 || !(colXs[0] > colXs[1]) {
			t.Fatalf("expected column 0 ('日') X > column 1 ('縦') X, got %v", colXs)
		}
	})

	t.Run("Rich vertical CJK layout supports LinkAt and CaretAt", func(t *testing.T) {
		f := buildTypoBitmapFont(false)
		rt := ParseRich("日[link=jp]本語[/link]\n縦書き")
		rl := LayoutRich(f, rt, RichOptions{Options: Options{WritingMode: WritingVerticalRL, LineSpacing: 4}})
		if len(rl.Lines) != 2 {
			t.Fatalf("rich vertical columns = %d, want 2", len(rl.Lines))
		}
		if !(rl.Lines[0].X > rl.Lines[1].X) {
			t.Fatalf("rich vertical col 0 X (%v) must be > col 1 X (%v)", rl.Lines[0].X, rl.Lines[1].X)
		}
		lbs := rl.LinkBounds(0)
		if len(lbs) == 0 {
			t.Fatal("expected link bounds in vertical rich layout")
		}
		hitPt := core.Point{X: lbs[0].Origin.X + lbs[0].Size.Width/2, Y: lbs[0].Origin.Y + 2}
		if idx, ok := rl.LinkAt(hitPt); !ok || idx != 0 {
			t.Fatalf("vertical LinkAt(%+v) = (%d, %v), want (0, true)", hitPt, idx, ok)
		}
		// CaretAt right of column 0 clamps to 0; left of column 1 clamps to end.
		if c := rl.CaretAt(core.Point{X: 100, Y: 5}); c != 0 {
			t.Fatalf("vertical CaretAt right of first col = %d, want 0", c)
		}
		if c := rl.CaretAt(core.Point{X: -10, Y: 5}); c != len([]rune(rt.PlainText())) {
			t.Fatalf("vertical CaretAt left of last col = %d, want %d", c, len([]rune(rt.PlainText())))
		}
	})
}

func TestVerticalCJKLineBreakKinsoku(t *testing.T) {
	f := buildTypoBitmapFont(false)
	// LineHeight = 18. MaxHeight = 56 fits 3 chars per column.
	// With "日本語。縦書" (6 chars), '。' must NOT start column 1 under LineBreakStrict.
	pls := f.Layout("日本語。縦書", 0, 0, Options{
		WritingMode: WritingVerticalRL,
		MaxHeight:   56,
		LineBreak:   LineBreakStrict,
	})
	var col1 strings.Builder
	for _, p := range pls {
		if p.Line == 1 {
			col1.WriteRune(p.Rune)
		}
	}
	if strings.HasPrefix(col1.String(), "。") {
		t.Fatalf("column 1 started with prohibited kinsoku '。': %q", col1.String())
	}
}

func TestReviewRegressionFixes(t *testing.T) {
	t.Run("concurrent Font.Draw and DrawRich with gradient and effects is race-free", func(t *testing.T) {
		f := buildTypoBitmapFont(false)
		grad := VerticalGradient(core.RGB(0xff0000), core.RGB(0x0000ff))
		fx := TextEffects{Outline: 1, OutlineColor: core.RGB(0x000000), Shadow: core.Point{X: 1, Y: 1}, ShadowColor: core.RGBA(0x000000, 0.5)}
		rt := ParseRich("ABCD [b]EFGH[/b]")

		var wg sync.WaitGroup
		for g := range 6 {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()
				for i := range 15 {
					d := &core.Drawing{}
					if (id+i)%2 == 0 {
						f.Draw(d, "ABCD EFGH", float32(id), float32(i), Options{
							Gradient: grad,
							Effects:  fx,
						})
					} else {
						DrawRich(d, f, rt, core.Point{X: core.Points(id), Y: core.Points(i)}, RichOptions{
							Options: Options{
								Gradient: grad,
								Effects:  fx,
							},
						})
					}
				}
			}(g)
		}
		wg.Wait()
	})

	t.Run("DrawPlatform AlignJustify keeps RTL words in logical order without double reversal", func(t *testing.T) {
		d := newHeadlessPlatformDrawing()
		style := PlatformStyle{
			Font:      core.Font{Size: 10},
			MaxWidth:  80,
			Align:     AlignJustify,
			Direction: DirectionRTL,
		}
		// Arabic words: logical order "مرحبا بالعالم اليوم" (5+1+7+1+5 = 19 chars -> wraps "اليوم").
		// Line 0 in logical order has "مرحبا" then "بالعالم" (5+1+7=13 chars * 6 = 78 <= 80 -> wait, use 2 shorter words so extra > 0).
		// "مرحبا بكم اليوم غدا" -> "مرحبا بكم" = 9*6 = 54 <= 80; "اليوم" wraps.
		DrawPlatform(d, "مرحبا بكم اليوم", 0, 10, style)
		var line0 []core.DrawOp
		for _, op := range d.Ops {
			if op.Kind == core.DrawFillText && math.Abs(float64(op.Y-10)) < 1e-3 {
				line0 = append(line0, op)
			}
		}
		if len(line0) != 2 {
			t.Fatalf("expected 2 justified RTL words on line 0, got %d (%+v)", len(line0), line0)
		}
		// Visually left-to-right: "بكم" on the left, "مرحبا" on the right — each in LOGICAL order (not reversed)!
		leftText := strings.Trim(d.OpText(&line0[0]), "\u200E\u200F")
		rightText := strings.Trim(d.OpText(&line0[1]), "\u200E\u200F")
		if leftText != "بكم" || rightText != "مرحبا" {
			t.Fatalf("RTL justified visual segments = [%q, %q], want logical [\"بكم\", \"مرحبا\"]", leftText, rightText)
		}
		if !(line0[0].X < line0[1].X) {
			t.Fatalf("expected left segment X (%v) < right segment X (%v)", line0[0].X, line0[1].X)
		}
		// Mixed-direction segments must be wrapped in direction marks.
		if !strings.HasPrefix(d.OpText(&line0[0]), "\u200F") || !strings.HasSuffix(d.OpText(&line0[0]), "\u200F") {
			t.Fatalf("expected RLM marks around RTL justified segment, got %q", d.OpText(&line0[0]))
		}
	})

	t.Run("TextGradient duplicate stops, single stop, and non-finite angle", func(t *testing.T) {
		red := core.RGB(0xff0000)
		green := core.RGB(0x00ff00)
		blue := core.RGB(0x0000ff)
		// Duplicate offset at 0.5 produces a hard step without NaN/division by zero.
		step := &TextGradient{
			Stops: []GradientStop{
				{Offset: 0, Color: red},
				{Offset: 0.5, Color: red},
				{Offset: 0.5, Color: blue},
				{Offset: 1, Color: blue},
			},
			Angle: float32(math.NaN()),
		}
		if got := step.Sample(0.49); got != red {
			t.Fatalf("Sample(0.49) = %#x, want red %#x", got, red)
		}
		if got := step.Sample(0.5); got != red {
			t.Fatalf("Sample(0.5) = %#x, want first stop at 0.5 (%#x)", got, red)
		}
		if got := step.Sample(0.51); got != blue {
			t.Fatalf("Sample(0.51) = %#x, want blue %#x", got, blue)
		}
		// Single stop returns that color everywhere.
		single := VerticalGradient(green)
		for _, tv := range []float32{-1, 0, 0.5, 1, 2} {
			if got := single.Sample(tv); got != green {
				t.Fatalf("single-stop Sample(%v) = %#x, want green %#x", tv, got, green)
			}
		}
		// Non-finite angle does not produce NaN endpoints.
		ng := normalizeGradient(step)
		x0, y0, x1, y1 := (gradientBox{x: 0, y: 0, w: 40, h: 20}).endpoints(ng)
		if !finite32(x0) || !finite32(y0) || !finite32(x1) || !finite32(y1) {
			t.Fatalf("non-finite gradient endpoints: (%v,%v)->(%v,%v)", x0, y0, x1, y1)
		}
	})

	t.Run("TabStops ignores negative/NaN/Inf/duplicate stops and advances past last stop", func(t *testing.T) {
		f := buildTypoBitmapFont(false)
		opts := Options{
			TabStops: []float32{-10, float32(math.NaN()), float32(math.Inf(1)), 40, 40},
			TabWidth: 30,
		}
		// 'A' at 0 (adv 10) -> first '\t' jumps to 40 -> 'B' at 40 (adv 10, pen 50) -> second '\t' past last stop 40 uses TabWidth 30 -> next multiple 60!
		pls := f.Layout("A\tB\tC", 0, 0, opts)
		if len(pls) != 3 {
			t.Fatalf("placements = %d, want 3", len(pls))
		}
		if pls[0].X != 0 || pls[1].X != 40 || pls[2].X != 60 {
			t.Fatalf("tab positions = [%v %v %v], want [0 40 60]", pls[0].X, pls[1].X, pls[2].X)
		}
	})

	t.Run("WritingVerticalRL with FitToBox and FitToBox with MaxLines", func(t *testing.T) {
		f := buildTypoBitmapFont(false)
		// 6 CJK chars vertically: at scale 1, colW=18, each char=18 -> 6*18=108 tall.
		// Box 40x50 with FitToBox should shrink so totalW <= 40 and totalH <= 50.
		vOpts := Options{
			WritingMode: WritingVerticalRL,
			MaxWidth:    40,
			MaxHeight:   50,
			FitToBox:    true,
			MinScale:    0.2,
		}
		vSz := f.Measure("日本語縦書き", vOpts)
		if !(float32(vSz.Width) <= 40+1e-2) || !(float32(vSz.Height) <= 50+1e-2) {
			t.Fatalf("vertical FitToBox size = %+v, want <= (40, 50)", vSz)
		}

		// FitToBox + MaxLines: "AA BB CC DD EE FF" in MaxWidth 60, MaxLines 2.
		// At scale 1 it wraps to 3 lines (> MaxLines 2), so FitToBox must shrink it to <= 2 lines!
		mlOpts := Options{
			MaxWidth: 60,
			MaxLines: 2,
			FitToBox: true,
			MinScale: 0.25,
		}
		pls := f.Layout("AA BB CC DD EE FF", 0, 0, mlOpts)
		maxLine := 0
		for _, p := range pls {
			if p.Line > maxLine {
				maxLine = p.Line
			}
		}
		if maxLine > 1 {
			t.Fatalf("FitToBox + MaxLines=2 produced line %d, want <= 1", maxLine)
		}
		if len(pls) != 12 {
			t.Fatalf("expected all 12 letters to fit after shrinking, got %d", len(pls))
		}
	})

	t.Run("Vertical SelectionBounds and LinkBounds merge within a column and never merge across columns at LineSpacing 0", func(t *testing.T) {
		f := buildTypoBitmapFont(false)
		// Two columns separated by '\n' with LineSpacing: 0 so columns touch horizontally.
		rt := ParseRich("[link=all]日本\n縦書[/link]")
		rl := LayoutRich(f, rt, RichOptions{Options: Options{WritingMode: WritingVerticalRL, LineSpacing: 0}})
		if len(rl.Lines) != 2 {
			t.Fatalf("vertical columns = %d, want 2", len(rl.Lines))
		}
		lbs := rl.LinkBounds(0)
		if len(lbs) != 2 {
			t.Fatalf("vertical LinkBounds across 2 touching columns = %d rects (%+v), want 2 (1 merged rect per column)", len(lbs), lbs)
		}
		// Each column has 2 characters of height 18 -> merged rect height must be 36 and width 18!
		for i, lb := range lbs {
			if !(math.Abs(float64(lb.Size.Width-18)) <= 1e-3) || !(math.Abs(float64(lb.Size.Height-36)) <= 1e-3) {
				t.Fatalf("vertical LinkBounds[%d] size = %+v, want {18 36}", i, lb.Size)
			}
		}
		sbs := rl.SelectionBounds(0, len([]rune(rt.PlainText())))
		if len(sbs) != 2 {
			t.Fatalf("vertical SelectionBounds across 2 touching columns = %d rects (%+v), want 2", len(sbs), sbs)
		}
		for i, sb := range sbs {
			if !(math.Abs(float64(sb.Size.Width-18)) <= 1e-3) || !(math.Abs(float64(sb.Size.Height-36)) <= 1e-3) {
				t.Fatalf("vertical SelectionBounds[%d] size = %+v, want {18 36}", i, sb.Size)
			}
		}
	})

	t.Run("Bitmap gradient underline uses layout-space FillRect and rotated platform glyphs transform gradient", func(t *testing.T) {
		f := buildTypoBitmapFont(false)
		d := &core.Drawing{}
		f.Draw(d, "ABCD", 10, 10, Options{
			Gradient: VerticalGradient(core.RGB(0xff0000), core.RGB(0x0000ff)),
			Effects:  TextEffects{Underline: true},
		})
		// Must emit DrawFillGradient followed by a direct FillRect path (no Scale transform between them).
		sawGrad := false
		sawScaleAfterGrad := false
		sawFillAfterGrad := false
		for _, op := range d.Ops {
			if op.Kind == core.DrawFillGradient {
				sawGrad = true
				continue
			}
			if sawGrad {
				if op.Kind == core.DrawScale {
					sawScaleAfterGrad = true
				}
				if op.Kind == core.DrawFill {
					sawFillAfterGrad = true
					break
				}
			}
		}
		if !sawGrad || !sawFillAfterGrad || sawScaleAfterGrad {
			t.Fatalf("bitmap gradient underline ops invalid: sawGrad=%v sawFill=%v sawScale=%v", sawGrad, sawFillAfterGrad, sawScaleAfterGrad)
		}

		// Rotated platform vertical glyph with gradient emits a rotated CanvasGradient inside DrawRotate.
		dp := newHeadlessPlatformDrawing()
		DrawPlatform(dp, "「日」", 10, 10, PlatformStyle{
			Font:        core.Font{Size: 16},
			WritingMode: WritingVerticalRL,
			Gradient:    VerticalGradient(core.RGB(0xff0000), core.RGB(0x0000ff)),
		})
		sawRotatedGrad := false
		inRotate := false
		for _, op := range dp.Ops {
			if op.Kind == core.DrawRotate {
				inRotate = true
			} else if op.Kind == core.DrawRestore && inRotate {
				inRotate = false
			} else if inRotate && op.Kind == core.DrawFillGradient && dp.OpGradient(&op) != nil {
				// For a vertical layout gradient (y0 != y1, x0 == x1), after inverse 90° CW rotation
				// lx = py - cy, ly = -(px - cx), the rotated gradient runs along local X (X1 != X2, Y1 == Y2)!
				g := dp.OpGradient(&op)
				if math.Abs(float64(g.X2-g.X1)) > 1 && math.Abs(float64(g.Y2-g.Y1)) < 1e-3 {
					sawRotatedGrad = true
				}
			}
		}
		if !sawRotatedGrad {
			t.Fatal("expected DrawPlatform vertical rotated glyph to set inverse-rotated CanvasGradient")
		}

		// Rich vertical bitmap & platform decorations with gradient.
		rt := ParseRich("[u]「日」[/u]")
		dRich := &core.Drawing{}
		DrawRich(dRich, f, rt, core.Point{X: 4, Y: 4}, RichOptions{
			Options: Options{
				WritingMode: WritingVerticalRL,
				Gradient:    VerticalGradient(core.RGB(0xff0000), core.RGB(0x0000ff)),
			},
		})
		sawRichGradDeco := false
		for _, op := range dRich.Ops {
			if op.Kind == core.DrawFillGradient {
				sawRichGradDeco = true
				break
			}
		}
		if !sawRichGradDeco {
			t.Fatal("expected DrawRich vertical underline to use DrawFillGradient")
		}
	})

	t.Run("WrapArbitrary AlignJustify flushes right margin and trailing whitespace does not soft-justify final line", func(t *testing.T) {
		f := buildTypoBitmapFont(false)
		// "AA BB CC": A/B/C=10, space=6. "AA BB" = 46, "AA BB " = 52 <= 55, "AA BB C" = 62 > 55.
		// WrapArbitrary trims the trailing space on line 0 ("AA BB") so AlignJustify flushes "BB" right edge to 55!
		pls := f.Layout("AA BB CC", 0, 0, Options{MaxWidth: 55, Wrap: WrapArbitrary, Align: AlignJustify})
		var l0 []GlyphPlacement
		for _, p := range pls {
			if p.Line == 0 {
				l0 = append(l0, p)
			}
		}
		if len(l0) != 4 {
			t.Fatalf("WrapArbitrary line 0 glyphs = %d, want 4", len(l0))
		}
		l0Right := l0[len(l0)-1].X + l0[len(l0)-1].Glyph.XAdvance
		if !(math.Abs(float64(l0Right-55)) <= 1e-3) {
			t.Fatalf("WrapArbitrary justified line 0 right edge = %v, want 55", l0Right)
		}

		// Paragraph ending with trailing whitespace that overflows MaxWidth must NOT mark the final visible line justifiable.
		res := LayoutLines("AA BB    ", LineLayoutOptions{MaxWidth: 50, Wrap: WrapWordSmart}, func(s string) float32 {
			return f.measureLogicalLine(s, 1)
		})
		if len(res.Lines) == 0 || res.lineCanJustify(len(res.Lines)-1) {
			t.Fatalf("final line of paragraph with trailing spaces must not be justifiable: lines=%q soft=%v", res.Lines, res.lineSoftBreak)
		}
	})

	t.Run("Rich table FitToBox propagates overflow and AlignJustify on RTL table aligns right", func(t *testing.T) {
		f := buildTypoBitmapFont(false)
		rt := ParseRich("[table=2][cell]AAAAA[/cell][cell]BBBBB[/cell][cell]CCCCC[/cell][cell]DDDDD[/cell][/table]")
		// At scale 1, table is > 100px wide and 2 rows tall (~40px). Fit into 60x24.
		rl := LayoutRich(f, rt, RichOptions{Options: Options{MaxWidth: 60, MaxHeight: 24, FitToBox: true, MinScale: 0.2}})
		if !(float32(rl.Size.Width) <= 60+1e-2) || !(float32(rl.Size.Height) <= 24+1e-2) {
			t.Fatalf("Rich table FitToBox size = %+v, want <= (60, 24)", rl.Size)
		}

		rtRTL := ParseRich("[table=1][cell]אב[/cell][/table]")
		rlRTL := LayoutRich(f, rtRTL, RichOptions{
			Options:   Options{MaxWidth: 100, Align: AlignJustify},
			Direction: DirectionRTL,
		})
		if len(rlRTL.Placements) == 0 || !(rlRTL.Placements[0].X >= 70) {
			t.Fatalf("RTL table with AlignJustify should align right (AlignStart), got placements=%+v", rlRTL.Placements)
		}
	})

	t.Run("SDFFont LayoutWorld and AppendWorldQuads handle vertical rotated glyphs and world units", func(t *testing.T) {
		sf := buildTypoSDFFont()
		quads := sf.AppendWorldQuads(nil, WorldView{}, WorldText{
			Text:   "「日」",
			Pos:    math3d.Vec3{X: 0, Y: 0, Z: 0},
			Size:   1.0,
			Facing: FacingFixed,
			Options: SDFOptions{
				WritingMode: WritingVerticalRL,
				MaxHeight:   5.0,
				TabWidth:    2.0,
			},
		})
		if len(quads) != 3 {
			t.Fatalf("AppendWorldQuads vertical count = %d, want 3", len(quads))
		}
		// Bracket '「' (quad 0) should be rotated differently from upright '日' (quad 1).
		if quads[0].Rot == quads[1].Rot {
			t.Fatalf("expected rotated bracket quad rotation (%+v) to differ from upright glyph (%+v)", quads[0].Rot, quads[1].Rot)
		}
	})
}
