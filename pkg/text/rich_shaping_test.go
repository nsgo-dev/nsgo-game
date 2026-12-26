package text_test

import (
	"image"
	"image/color"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	lrm = "\u200E"
	rlm = "\u200F"
	zwj = "\u200D"
)

// Without a platform text engine, core.Drawing measures every rune 0.6 of the font size wide: 6 points at size 10.
var shapingStyle = text.PlatformStyle{Font: core.Font{Size: 10}}

type drawnText struct {
	Text string
	X, Y float32
}

func fillTexts(d *core.Drawing) []drawnText {
	var out []drawnText
	for _, op := range d.Ops {
		if op.Kind == core.DrawFillText {
			out = append(out, drawnText{d.OpText(&op), op.X, op.Y})
		}
	}
	return out
}

func nearPt(a, b float32) bool { return math.Abs(float64(a-b)) < 1e-3 }

func TestRichPlatformShapesArabicRunWhole(t *testing.T) {
	const s = "مرحبا بك"
	d := &core.Drawing{}
	text.DrawRichPlatform(d, text.ParseRich(s), core.Point{}, shapingStyle, text.RichOptions{})
	got := fillTexts(d)
	if len(got) != 1 || got[0].Text != rlm+s+rlm || !nearPt(got[0].X, 0) {
		t.Fatalf("FillText = %+v, want the whole line once in logical order between right-to-left marks", got)
	}

	layout := text.LayoutRichPlatform(&core.Drawing{}, text.ParseRich(s), shapingStyle, text.RichOptions{})
	if len(layout.Placements) != 7 {
		t.Fatalf("placements = %d, want 7 (one per letter, none for the space)", len(layout.Placements))
	}
	first, last := layout.Placements[0], layout.Placements[len(layout.Placements)-1]
	if first.Text != "ك" || first.Index != 7 || !nearPt(first.X, 0) {
		t.Fatalf("leftmost placement = %q index %d at %v, want the logical last letter at 0", first.Text, first.Index, first.X)
	}
	if last.Text != "م" || last.Index != 0 || !nearPt(last.X, 42) || !nearPt(last.W, 6) {
		t.Fatalf("rightmost placement = %q index %d at %v width %v, want the logical first letter at 42", last.Text, last.Index, last.X, last.W)
	}
	for i := 1; i < len(layout.Placements); i++ {
		if !(layout.Placements[i].X > layout.Placements[i-1].X) {
			t.Fatalf("placements are not left to right: %+v", layout.Placements)
		}
	}
}

func TestRichPlatformOrdersHebrewWithNumbersAndLatin(t *testing.T) {
	d := &core.Drawing{}
	text.DrawRichPlatform(d, text.ParseRich("abc שלום 123 def"), core.Point{}, shapingStyle, text.RichOptions{Direction: text.DirectionLTR})
	// The right-to-left stretch "שלום 123" draws with the number on its left; each run keeps its logical text.
	want := []drawnText{
		{lrm + "abc " + lrm, 0, 0},
		{lrm + "123" + lrm, 24, 0},
		{rlm + "שלום " + rlm, 42, 0},
		{lrm + " def" + lrm, 72, 0},
	}
	got := fillTexts(d)
	if len(got) != len(want) {
		t.Fatalf("FillText = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i].Text != want[i].Text || !nearPt(got[i].X, want[i].X) {
			t.Fatalf("FillText[%d] = %+v, want %q at %v (all: %+v)", i, got[i], want[i].Text, want[i].X, got)
		}
	}
}

func TestRichPlatformLeftToRightLineHasNoMarks(t *testing.T) {
	d := &core.Drawing{}
	text.DrawRichPlatform(d, text.ParseRich("Hello world"), core.Point{}, shapingStyle, text.RichOptions{})
	if got := fillTexts(d); len(got) != 1 || got[0].Text != "Hello world" {
		t.Fatalf("FillText = %+v, want one plain span", got)
	}
}

func TestRichPlatformWaveKeepsClustersWhole(t *testing.T) {
	for _, s := range []string{"नमस्ते", "👩\u200D💻👍🏽🇯🇵"} {
		d := &core.Drawing{}
		rt := text.ParseRich("[wave]" + s + "[/wave]")
		text.DrawRichPlatform(d, rt, core.Point{}, shapingStyle, text.RichOptions{Elapsed: 0.3})
		var got []string
		for _, op := range fillTexts(d) {
			got = append(got, op.Text)
		}
		if want := text.GraphemeClusters(s); !reflect.DeepEqual(got, want) {
			t.Fatalf("%q: per-cluster FillText = %q, want the grapheme clusters %q", s, got, want)
		}
		layout := text.LayoutRichPlatform(&core.Drawing{}, rt, shapingStyle, text.RichOptions{})
		if len(layout.Placements) != len(got) || layout.TotalUnits != len(got) {
			t.Fatalf("%q: %d placements and %d units, want one per cluster (%d)", s, len(layout.Placements), layout.TotalUnits, len(got))
		}
		for i, p := range layout.Placements {
			if p.Text != got[i] || p.Index != i {
				t.Fatalf("%q: placement %d = %q index %d, want %q index %d", s, i, p.Text, p.Index, got[i], i)
			}
		}
	}
}

func TestRichPlatformArabicEffectsKeepJoinedForms(t *testing.T) {
	d := &core.Drawing{}
	text.DrawRichPlatform(d, text.ParseRich("[wave]سلام[/wave]"), core.Point{}, shapingStyle, text.RichOptions{})
	// Alef joins only the letter before it, so meem after it stays in its isolated form and takes no joiner.
	want := []string{rlm + "س" + zwj + rlm, rlm + zwj + "ل" + zwj + rlm, rlm + zwj + "ا" + rlm, rlm + "م" + rlm}
	got := fillTexts(d)
	if len(got) != len(want) {
		t.Fatalf("FillText = %+v, want %q", got, want)
	}
	for i := range want {
		if got[i].Text != want[i] {
			t.Fatalf("FillText[%d] = %q, want %q", i, got[i].Text, want[i])
		}
		if i > 0 && !(got[i].X < got[i-1].X) {
			t.Fatalf("logical clusters do not run right to left: %+v", got)
		}
	}

	d = &core.Drawing{}
	text.DrawRichPlatform(d, text.ParseRich("[color=#ff0000]س[/color]لام"), core.Point{}, shapingStyle, text.RichOptions{})
	got = fillTexts(d)
	if len(got) != 2 || got[0].Text != rlm+"س"+zwj+rlm || got[1].Text != rlm+zwj+"لام"+rlm {
		t.Fatalf("FillText across a color change = %+v, want two spans joined by zero width joiners", got)
	}
	if !nearPt(got[0].X, 18) || !nearPt(got[1].X, 0) {
		t.Fatalf("spans at %v and %v, want the logical first letter rightmost at 18 and the rest at 0", got[0].X, got[1].X)
	}

	// Neither a right-joining letter (dal) before a boundary nor a non-joining one (hamza) on either side of it takes a joiner.
	for _, c := range []struct{ markup, first, second string }{
		{"[color=#ff0000]بد[/color]ب", "بد", "ب"},
		{"[color=#ff0000]ب[/color]ءب", "ب", "ءب"},
		{"[color=#ff0000]بء[/color]ب", "بء", "ب"},
	} {
		d = &core.Drawing{}
		text.DrawRichPlatform(d, text.ParseRich(c.markup), core.Point{}, shapingStyle, text.RichOptions{})
		got = fillTexts(d)
		if len(got) != 2 || got[0].Text != rlm+c.first+rlm || got[1].Text != rlm+c.second+rlm {
			t.Fatalf("FillText for %q = %+v, want %q and %q with no joiners", c.markup, got, c.first, c.second)
		}
	}
}

func TestRichPlatformTypewriterRevealsRightToLeftFromTheRight(t *testing.T) {
	tw := text.NewTypewriterString("שלום", 10)
	tw.Update(0.11)
	tw.Update(0.11)
	d := &core.Drawing{}
	tw.DrawPlatform(d, core.Point{X: 100}, shapingStyle, text.RichOptions{})
	got := fillTexts(d)
	if len(got) != 1 || got[0].Text != rlm+"של"+rlm || !nearPt(got[0].X, 112) {
		t.Fatalf("FillText = %+v, want the first two letters at the run's right end (112)", got)
	}

	// A revealed Arabic letter keeps the form that joins the next, still hidden one.
	tw = text.NewTypewriterString("سلام", 10)
	tw.Update(0.11)
	tw.Update(0.11)
	d = &core.Drawing{}
	tw.DrawPlatform(d, core.Point{}, shapingStyle, text.RichOptions{})
	if got := fillTexts(d); len(got) != 1 || got[0].Text != rlm+"سل"+zwj+rlm {
		t.Fatalf("FillText = %+v, want the revealed prefix with a trailing joiner", got)
	}

	tw = text.NewTypewriterString("👩\u200D💻👍🏽", 10)
	tw.Update(0.11)
	d = &core.Drawing{}
	tw.DrawPlatform(d, core.Point{}, shapingStyle, text.RichOptions{})
	if got := fillTexts(d); len(got) != 1 || got[0].Text != "👩\u200D💻" {
		t.Fatalf("FillText = %+v, want the whole first emoji sequence", got)
	}
}

func TestRichPlatformMultiLineRightToLeftKeepsLineOrder(t *testing.T) {
	d := &core.Drawing{}
	style := shapingStyle
	style.MaxWidth = 24
	text.DrawRichPlatform(d, text.ParseRich("אבג דהו"), core.Point{}, style, text.RichOptions{})
	got := fillTexts(d)
	if len(got) != 2 || !strings.Contains(got[0].Text, "אבג") || !strings.Contains(got[1].Text, "דהו") || !(got[1].Y > got[0].Y) {
		t.Fatalf("FillText = %+v, want the logical first word on the first line", got)
	}
}

func makeFixedWidthTestFont(chars string, adv float32) *text.Font {
	runes := []rune(chars)
	imgW := max(int(adv)*len(runes), int(adv))
	img := image.NewRGBA(image.Rect(0, 0, imgW, 10))
	img.SetRGBA(0, 0, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	f := &text.Font{
		Face:       "fixed",
		Size:       10,
		LineHeight: 12,
		Base:       10,
		Pages: map[int]*sprite.Atlas{
			0: {
				Image:  core.ImageSource{Pixels: img, Size: core.Size{Width: core.Points(imgW), Height: 10}},
				Frames: map[string]sprite.Frame{},
			},
		},
		Glyphs: map[rune]text.Glyph{},
	}
	for i, r := range runes {
		if _, exists := f.Glyphs[r]; exists {
			continue
		}
		fr := sprite.Frame{Name: string(r), X: float32(i) * adv, W: adv, H: 10, Width: adv, Height: 10}
		f.Pages[0].Frames[fr.Name] = fr
		f.Glyphs[r] = text.Glyph{ID: r, Frame: fr, XAdvance: adv}
	}
	return f
}

type drawnBitmapGlyph struct {
	srcX, x, y float32
}

func drawnBitmapGlyphs(d *core.Drawing) []drawnBitmapGlyph {
	var out []drawnBitmapGlyph
	for i := range d.Ops {
		op := &d.Ops[i]
		switch op.Kind {
		case core.DrawImage:
			out = append(out, drawnBitmapGlyph{srcX: op.X1, x: op.X, y: op.Y})
		case core.DrawAtlas:
			for _, s := range d.AtlasSprites(op) {
				out = append(out, drawnBitmapGlyph{
					srcX: float32(s.Rect.Origin.X),
					x:    s.Transform.TX,
					y:    s.Transform.TY,
				})
			}
		}
	}
	return out
}

func TestDirectionAutoResolvesPerParagraphAcrossWrappedLines(t *testing.T) {
	// Paragraph starts with Arabic/Hebrew, wraps so line 1 starts with Latin or digits + '!'.
	// Under UAX #9 P2/P3, line 1 inherits the paragraph's RTL base direction, so '!' stays on the visual left of "NSGo" / "123" and AlignStart right-aligns both lines.
	t.Run("platform rich layout and draw", func(t *testing.T) {
		style := shapingStyle
		style.MaxWidth = 42 // 7 chars at 6pt; "مرحبا" (30pt) wraps before "NSGo!" (30pt)
		style.Align = text.AlignStart
		rt := text.ParseRich("مرحبا NSGo!")
		d := &core.Drawing{}
		text.DrawRichPlatform(d, rt, core.Point{}, style, text.RichOptions{})
		got := fillTexts(d)
		// Line 0: "مرحبا" (width 30, right-aligned at 42-30=12).
		// Line 1: RTL base -> "!" (lvl 1, leftmost at 12) then "NSGo" (lvl 2, at 18).
		want := []drawnText{
			{rlm + "مرحبا" + rlm, 12, 0},
			{rlm + "!" + rlm, 12, 12},
			{lrm + "NSGo" + lrm, 18, 12},
		}
		if len(got) != len(want) {
			t.Fatalf("FillText = %+v, want %+v", got, want)
		}
		for i := range want {
			if got[i].Text != want[i].Text || !nearPt(got[i].X, want[i].X) {
				t.Fatalf("FillText[%d] = %+v, want %q at X=%v (all: %+v)", i, got[i], want[i].Text, want[i].X, got)
			}
		}

		// AlignEnd aligns both wrapped lines of the RTL paragraph to the visual left (X=0).
		style.Align = text.AlignEnd
		layout := text.LayoutRichPlatform(&core.Drawing{}, rt, style, text.RichOptions{})
		if len(layout.Lines) != 2 || !nearPt(layout.Lines[0].X, 0) || !nearPt(layout.Lines[1].X, 0) {
			t.Fatalf("AlignEnd lines = %+v, want both lines at X=0", layout.Lines)
		}
	})

	t.Run("bitmap rich layout, bitmap font, and SDF font", func(t *testing.T) {
		f := makeFixedWidthTestFont("אבג NSGo123!…world ", 10)
		// MaxWidth=60: "אבג" (30pt) wraps before "NSGo!" (50pt).
		richLay := text.LayoutRich(f, text.ParseRich("אבג NSGo!"), text.RichOptions{
			Options: text.Options{MaxWidth: 60, Align: text.AlignStart},
		})
		if len(richLay.Lines) != 2 {
			t.Fatalf("LayoutRich lines = %d, want 2", len(richLay.Lines))
		}
		if !nearPt(richLay.Lines[0].X, 30) || !nearPt(richLay.Lines[1].X, 10) {
			t.Fatalf("LayoutRich AlignStart line Xs = (%v, %v), want (30, 10)", richLay.Lines[0].X, richLay.Lines[1].X)
		}
		var line1Runes []rune
		for _, p := range richLay.Placements {
			if p.Line == 1 {
				line1Runes = append(line1Runes, p.Rune)
			}
		}
		if got, want := string(line1Runes), "!NSGo"; got != want {
			t.Fatalf("LayoutRich line 1 visual runes = %q, want %q", got, want)
		}

		// Plain bitmap Font.Layout: neutral/digit continuation line "123!" inherits paragraph RTL.
		ps := f.Layout("אבג 123!", 0, 0, text.Options{MaxWidth: 60, Align: text.AlignStart})
		var bmLine1 []rune
		var bmLine1FirstX float32 = -1
		for _, p := range ps {
			if p.Line == 1 {
				if bmLine1FirstX < 0 {
					bmLine1FirstX = p.X
				}
				bmLine1 = append(bmLine1, p.Rune)
			}
		}
		if got, want := string(bmLine1), "!123"; got != want || !nearPt(bmLine1FirstX, 20) {
			t.Fatalf("Font.Layout line 1 = %q at X=%v, want %q at X=20", got, bmLine1FirstX, want)
		}

		// Overrun ellipsis on continuation line of RTL paragraph keeps ellipsis on the visual left.
		psEll := f.Layout("אבג NSGo world", 0, 0, text.Options{
			MaxWidth: 60,
			MaxLines: 2,
			Overrun:  text.OverrunEllipsis,
			Align:    text.AlignStart,
		})
		var ellLine1 []rune
		for _, p := range psEll {
			if p.Line == 1 {
				ellLine1 = append(ellLine1, p.Rune)
			}
		}
		if len(ellLine1) == 0 || ellLine1[0] != '…' {
			t.Fatalf("Font.Layout RTL overrun continuation line = %q, want leading visual '…'", string(ellLine1))
		}

		// SDFFont.Layout inherits paragraph direction identically.
		sdf := &text.SDFFont{Face: f.Face, Size: f.Size, LineHeight: f.LineHeight, Base: f.Base, Glyphs: f.Glyphs}
		sdfPS := sdf.Layout("אבג NSGo!", 0, 0, text.SDFOptions{MaxWidth: 60, Align: text.AlignStart})
		var sdfLine1 []rune
		var sdfLine1X float32 = -1
		for _, p := range sdfPS {
			if p.Line == 1 {
				if sdfLine1X < 0 {
					sdfLine1X = p.X
				}
				sdfLine1 = append(sdfLine1, p.Rune)
			}
		}
		if got, want := string(sdfLine1), "!NSGo"; got != want || !nearPt(sdfLine1X, 10) {
			t.Fatalf("SDFFont.Layout line 1 = %q at X=%v, want %q at X=10", got, sdfLine1X, want)
		}
	})
}

func TestAlignStartAndEndFollowParagraphDirection(t *testing.T) {
	// Two paragraphs: paragraph 0 is RTL ("אבג", 3 chars), paragraph 1 is LTR ("abcde", 5 chars).
	const twoPara = "אבג\nabcde"
	f := makeFixedWidthTestFont("אבגabcde123! ", 10)

	t.Run("mixed-direction paragraphs in box mode", func(t *testing.T) {
		// Platform rich text (MaxWidth=100, char=6pt: line 0 width 18, line 1 width 30).
		style := shapingStyle
		style.MaxWidth = 100
		style.Align = text.AlignStart
		layStart := text.LayoutRichPlatform(&core.Drawing{}, text.ParseRich(twoPara), style, text.RichOptions{})
		if len(layStart.Lines) != 2 || !nearPt(layStart.Lines[0].X, 82) || !nearPt(layStart.Lines[1].X, 0) {
			t.Fatalf("LayoutRichPlatform AlignStart lines = %+v, want Xs (82, 0)", layStart.Lines)
		}
		style.Align = text.AlignEnd
		layEnd := text.LayoutRichPlatform(&core.Drawing{}, text.ParseRich(twoPara), style, text.RichOptions{})
		if len(layEnd.Lines) != 2 || !nearPt(layEnd.Lines[0].X, 0) || !nearPt(layEnd.Lines[1].X, 70) {
			t.Fatalf("LayoutRichPlatform AlignEnd lines = %+v, want Xs (0, 70)", layEnd.Lines)
		}

		// Explicit DirectionRTL and DirectionLTR override DirectionAuto for all paragraphs.
		style.Align = text.AlignStart
		layForceRTL := text.LayoutRichPlatform(&core.Drawing{}, text.ParseRich(twoPara), style, text.RichOptions{Direction: text.DirectionRTL})
		if !nearPt(layForceRTL.Lines[0].X, 82) || !nearPt(layForceRTL.Lines[1].X, 70) {
			t.Fatalf("DirectionRTL AlignStart Xs = (%v, %v), want (82, 70)", layForceRTL.Lines[0].X, layForceRTL.Lines[1].X)
		}
		layForceLTR := text.LayoutRichPlatform(&core.Drawing{}, text.ParseRich(twoPara), style, text.RichOptions{Direction: text.DirectionLTR})
		if !nearPt(layForceLTR.Lines[0].X, 0) || !nearPt(layForceLTR.Lines[1].X, 0) {
			t.Fatalf("DirectionLTR AlignStart Xs = (%v, %v), want (0, 0)", layForceLTR.Lines[0].X, layForceLTR.Lines[1].X)
		}

		// Bitmap LayoutRich & Font.Layout & Font.Draw (MaxWidth=100, char=10pt: line 0 width 30, line 1 width 50).
		bmRich := text.LayoutRich(f, text.ParseRich(twoPara), text.RichOptions{
			Options: text.Options{MaxWidth: 100, Align: text.AlignStart},
		})
		if !nearPt(bmRich.Lines[0].X, 70) || !nearPt(bmRich.Lines[1].X, 0) {
			t.Fatalf("LayoutRich AlignStart Xs = (%v, %v), want (70, 0)", bmRich.Lines[0].X, bmRich.Lines[1].X)
		}
		dBM := &core.Drawing{}
		f.Draw(dBM, twoPara, 10, 0, text.Options{MaxWidth: 100, Align: text.AlignStart})
		var firstLineMinX, secondLineMinX float32 = 1e9, 1e9
		for _, g := range drawnBitmapGlyphs(dBM) {
			if g.y < 10 {
				firstLineMinX = min(firstLineMinX, g.x)
			} else {
				secondLineMinX = min(secondLineMinX, g.x)
			}
		}
		if !nearPt(firstLineMinX, 80) || !nearPt(secondLineMinX, 10) {
			t.Fatalf("Font.Draw AlignStart min Xs = (%v, %v), want (80, 10)", firstLineMinX, secondLineMinX)
		}

		// DrawPlatform switches TextAlign per paragraph and aligns underline decorations to match.
		dPlat := &core.Drawing{}
		platStyle := shapingStyle
		platStyle.MaxWidth = 100
		platStyle.Align = text.AlignStart
		platStyle.Effects = text.TextEffects{Underline: true}
		text.DrawPlatform(dPlat, twoPara, 10, 0, platStyle)
		type alignDraw struct {
			align core.TextAlign
			text  string
			x     float32
		}
		var draws []alignDraw
		var rectXs []float32
		for _, op := range dPlat.Ops {
			switch op.Kind {
			case core.DrawFillText:
				draws = append(draws, alignDraw{op.TextAlign(), dPlat.OpText(&op), op.X})
			case core.DrawRect:
				rectXs = append(rectXs, op.X)
			}
		}
		wantDraws := []alignDraw{
			{core.TextAlignRight, "אבג", 110},
			{core.TextAlignLeft, "abcde", 10},
		}
		if !reflect.DeepEqual(draws, wantDraws) {
			t.Fatalf("DrawPlatform AlignStart ops = %+v, want %+v", draws, wantDraws)
		}
		// Underline rects: line 0 at 110 - 18 = 92, line 1 at 10.
		if len(rectXs) != 2 || !nearPt(rectXs[0], 92) || !nearPt(rectXs[1], 10) {
			t.Fatalf("DrawPlatform AlignStart underline Xs = %v, want [92 10]", rectXs)
		}

		// SDFFont.Draw underline spans also follow per-paragraph AlignStart.
		sdf := &text.SDFFont{Face: f.Face, Size: f.Size, LineHeight: f.LineHeight, Base: f.Base, Glyphs: f.Glyphs}
		dSDF := &core.Drawing{}
		sdf.Draw(dSDF, twoPara, 10, 0, text.SDFOptions{
			MaxWidth: 100,
			Align:    text.AlignStart,
			Effects:  text.TextEffects{Underline: true},
		})
		var sdfRectXs []float32
		for _, op := range dSDF.Ops {
			if op.Kind == core.DrawRect {
				sdfRectXs = append(sdfRectXs, op.X)
			}
		}
		if len(sdfRectXs) != 2 || !nearPt(sdfRectXs[0], 80) || !nearPt(sdfRectXs[1], 10) {
			t.Fatalf("SDFFont.Draw AlignStart underline Xs = %v, want [80 10]", sdfRectXs)
		}
	})

	t.Run("anchor mode, neutral-only paragraph, and non-finite MaxWidth", func(t *testing.T) {
		// MaxWidth == 0: RTL AlignStart anchors right edge at x=100 (startX = 100 - 30 = 70).
		psRTLStart := f.Layout("אבג", 100, 0, text.Options{Align: text.AlignStart})
		if len(psRTLStart) != 3 || !nearPt(psRTLStart[0].X, 70) {
			t.Fatalf("RTL anchor AlignStart X = %+v, want 70", psRTLStart)
		}
		psRTLEnd := f.Layout("אבג", 100, 0, text.Options{Align: text.AlignEnd})
		if len(psRTLEnd) != 3 || !nearPt(psRTLEnd[0].X, 100) {
			t.Fatalf("RTL anchor AlignEnd X = %+v, want 100", psRTLEnd)
		}
		// Neutral-only paragraph defaults to LTR under DirectionAuto.
		psNeutral := f.Layout("123!", 0, 0, text.Options{MaxWidth: 100, Align: text.AlignStart})
		if len(psNeutral) != 4 || !nearPt(psNeutral[0].X, 0) {
			t.Fatalf("neutral paragraph AlignStart = %+v, want LTR at X=0", psNeutral)
		}
		// Non-finite and negative MaxWidth stay finite with AlignStart/AlignEnd.
		for _, mw := range []float32{float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1)), -20} {
			for _, al := range []text.Align{text.AlignStart, text.AlignEnd} {
				ps := f.Layout("אבג", 50, 0, text.Options{MaxWidth: mw, Align: al})
				if len(ps) != 3 {
					t.Fatalf("MaxWidth=%v align=%v: got %d placements, want 3", mw, al, len(ps))
				}
				for _, p := range ps {
					if math.IsNaN(float64(p.X)) || math.IsInf(float64(p.X), 0) {
						t.Fatalf("MaxWidth=%v align=%v: non-finite X=%v", mw, al, p.X)
					}
				}
			}
		}
	})
}

func TestFontLayoutDirectionLTRStillReordersEmbeddedRTL(t *testing.T) {
	f := makeFixedWidthTestFont("abc אבג", 10)
	var got []rune
	for _, p := range f.Layout("abc אבג", 0, 0, text.Options{Direction: text.DirectionLTR}) {
		got = append(got, p.Rune)
	}
	if want := "abc גבא"; string(got) != want {
		t.Fatalf("Font.Layout(DirectionLTR) = %q, want %q", string(got), want)
	}

	// Font.Draw with MaxWidth=0 and DirectionLTR must also reorder embedded RTL (no ASCII fast-path bypass).
	d := &core.Drawing{}
	f.Draw(d, "abc אבג", 0, 0, text.Options{Direction: text.DirectionLTR})
	ps := f.Layout("abc אבג", 0, 0, text.Options{Direction: text.DirectionLTR})
	glyphs := drawnBitmapGlyphs(d)
	if len(glyphs) != len(ps) {
		t.Fatalf("Font.Draw emitted %d glyph draws, want %d", len(glyphs), len(ps))
	}
	for i, p := range ps {
		if !nearPt(glyphs[i].srcX, p.Glyph.Frame.X) || !nearPt(glyphs[i].x, p.X) {
			t.Fatalf("Font.Draw glyph %d = %+v, want frame.X=%v at X=%v", i, glyphs[i], p.Glyph.Frame.X, p.X)
		}
	}
}

func TestRichPlatformThaiClustersUnderWaveAndTypewriter(t *testing.T) {
	const thai = "ก้ำ สวัสดี"
	wantClusters := text.GraphemeClusters(thai)
	if len(wantClusters) >= len([]rune(thai)) {
		t.Fatalf("expected Thai string %q to combine marks into fewer clusters than runes", thai)
	}

	d := &core.Drawing{}
	rt := text.ParseRich("[wave]" + thai + "[/wave]")
	text.DrawRichPlatform(d, rt, core.Point{}, shapingStyle, text.RichOptions{Elapsed: 0.25})
	var gotWave []string
	for _, op := range fillTexts(d) {
		gotWave = append(gotWave, op.Text)
	}
	var wantVisible []string
	for _, cl := range wantClusters {
		if cl != " " {
			wantVisible = append(wantVisible, cl)
		}
	}
	if !reflect.DeepEqual(gotWave, wantVisible) {
		t.Fatalf("Thai [wave] FillText = %q, want clusters %q", gotWave, wantVisible)
	}

	tw := text.NewTypewriterString(thai, 10)
	if tw.TotalCount() != len(wantClusters) {
		t.Fatalf("Thai Typewriter.TotalCount() = %d, want %d clusters", tw.TotalCount(), len(wantClusters))
	}
	tw.Update(0.11)
	d = &core.Drawing{}
	tw.DrawPlatform(d, core.Point{}, shapingStyle, text.RichOptions{})
	if got := fillTexts(d); len(got) != 1 || got[0].Text != wantClusters[0] {
		t.Fatalf("Thai Typewriter step 1 = %+v, want whole first cluster %q", got, wantClusters[0])
	}
}
