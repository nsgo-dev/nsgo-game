package text

import (
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

func fillTextOps(d *core.Drawing) []core.DrawOp {
	var ops []core.DrawOp
	for _, op := range d.Ops {
		if op.Kind == core.DrawFillText {
			ops = append(ops, op)
		}
	}
	return ops
}

func TestLetterSpacingGaps(t *testing.T) {
	for _, tc := range []struct {
		line string
		want int
	}{
		{"", 0},
		{"A", 0},
		{"ABCD", 3},
		{"AB CD", 4},
		{"ab\tcd", 2},
		{"e\u0301te\u0301", 2},
		{"سلام", 0},
		{"سلام عليكم", 2},
		{"日本語", 2},
	} {
		if got := LetterSpacingGaps(tc.line); got != tc.want {
			t.Errorf("LetterSpacingGaps(%q) = %d, want %d", tc.line, got, tc.want)
		}
	}
}

func TestPlatformLetterSpacingWidensEachGap(t *testing.T) {
	// The headless engine sets each character 0.6 of the font size wide: 6 pt at size 10.
	d := newHeadlessPlatformDrawing()
	plain := PlatformStyle{Font: core.Font{Size: 10}}
	spaced := plain
	spaced.LetterSpacing = 2
	if got := MeasurePlatform(d, "ABCD", plain).Width; got != 24 {
		t.Fatalf("plain width = %v, want 24", got)
	}
	if got := MeasurePlatform(d, "ABCD", spaced).Width; got != 24+3*2 {
		t.Fatalf("spaced width = %v, want 30", got)
	}

	DrawPlatform(d, "ABCD", 5, 10, spaced)
	ops := fillTextOps(d)
	if len(ops) != 4 {
		t.Fatalf("spaced draw ops = %d, want one per character: %+v", len(ops), ops)
	}
	for i, op := range ops {
		if want := float32(5 + 8*i); !(math.Abs(float64(op.X-want)) <= 1e-4) || d.OpText(&op) != string("ABCD"[i]) {
			t.Errorf("op %d = %q at %v, want %q at %v", i, d.OpText(&op), op.X, string("ABCD"[i]), want)
		}
	}

	// Right alignment uses the spaced width, so the last character ends at x.
	d = newHeadlessPlatformDrawing()
	right := spaced
	right.Align = AlignRight
	right.MaxWidth = 100
	DrawPlatform(d, "ABCD", 0, 10, right)
	ops = fillTextOps(d)
	if last := ops[len(ops)-1]; !(math.Abs(float64(last.X+6-100)) <= 1e-4) {
		t.Fatalf("right-aligned last character ends at %v, want 100", last.X+6)
	}

	// Negative spacing tightens.
	tight := plain
	tight.LetterSpacing = -1
	if got := MeasurePlatform(d, "ABCD", tight).Width; got != 21 {
		t.Fatalf("tight width = %v, want 21", got)
	}
}

func TestPlatformLetterSpacingKeepsCursiveWordsJoinedAndTabsAtStops(t *testing.T) {
	d := newHeadlessPlatformDrawing()
	style := PlatformStyle{Font: core.Font{Size: 10}, LetterSpacing: 3}
	DrawPlatform(d, "سلام", 0, 10, style)
	ops := fillTextOps(d)
	if len(ops) != 1 || !strings.Contains(d.OpText(&ops[0]), "سلام") {
		t.Fatalf("Arabic word split by letter spacing: %+v", ops)
	}

	// The tab advances to the 40 pt stop with no spacing on either side of it.
	d = newHeadlessPlatformDrawing()
	style.TabWidth = 40
	if got := MeasurePlatform(d, "AB\tC", style).Width; got != 46 {
		t.Fatalf("tabbed width = %v, want 46", got)
	}
	DrawPlatform(d, "AB\tC", 0, 10, style)
	ops = fillTextOps(d)
	if len(ops) != 3 || ops[1].X != 9 || ops[2].X != 40 {
		t.Fatalf("tabbed ops = %+v, want A at 0, B at 9, C at 40", ops)
	}
}

func TestPlatformLetterSpacingJustifiesToTheBox(t *testing.T) {
	d := newHeadlessPlatformDrawing()
	style := PlatformStyle{Font: core.Font{Size: 10}, MaxWidth: 70, Align: AlignJustify, LetterSpacing: 1}
	// "AA BB CC" is 8 characters and 7 gaps, 55 pt; adding " DD" would make it 76 pt, so DD wraps.
	DrawPlatform(d, "AA BB CC DD", 5, 10, style)
	var line0 []core.DrawOp
	for _, op := range fillTextOps(d) {
		if op.Y == 10 {
			line0 = append(line0, op)
		}
	}
	if len(line0) != 6 {
		t.Fatalf("justified line 0 ops = %d, want 6 spaced characters: %+v", len(line0), line0)
	}
	if line0[1].X-line0[0].X != 7 {
		t.Fatalf("characters inside a word are %v apart, want 6 + 1", line0[1].X-line0[0].X)
	}
	if end := line0[5].X + 6; !(math.Abs(float64(end-75)) <= 1e-4) {
		t.Fatalf("justified line ends at %v, want 75", end)
	}
}

func TestPlatformLineHeightScaleSpacesLines(t *testing.T) {
	// The headless line height is 1.2 times the font size: 12 pt at size 10.
	d := newHeadlessPlatformDrawing()
	style := PlatformStyle{Font: core.Font{Size: 10}, LineHeightScale: 1.5}
	if got := MeasurePlatform(d, "A\nB", style).Height; got != 36 {
		t.Fatalf("height = %v, want 2 lines of 18", got)
	}
	DrawPlatform(d, "A\nB", 0, 100, style)
	ops := fillTextOps(d)
	if len(ops) != 2 || ops[0].Y != 100 || ops[1].Y != 118 {
		t.Fatalf("alphabetic ops = %+v, want baselines 100 and 118", ops)
	}

	// With a top baseline half of the added 6 pt sits above each line, centering it in its line box.
	d = newHeadlessPlatformDrawing()
	style.Baseline = core.BaselineTop
	DrawPlatform(d, "A\nB", 0, 100, style)
	ops = fillTextOps(d)
	if len(ops) != 2 || ops[0].Y != 103 || ops[1].Y != 121 {
		t.Fatalf("top ops = %+v, want tops 103 and 121", ops)
	}

	// Vertical writing scales the column width and spaces clusters down the column.
	vertical := PlatformStyle{Font: core.Font{Size: 10}, WritingMode: WritingVerticalRL}
	base := MeasurePlatform(d, "日本語", vertical)
	vertical.LetterSpacing = 2
	vertical.LineHeightScale = 1.5
	got := MeasurePlatform(d, "日本語", vertical)
	if got.Width != base.Width*1.5 || got.Height != base.Height*1.5+2*2 {
		t.Fatalf("vertical size = %+v, base %+v; want width x1.5 and height x1.5 + 4", got, base)
	}
}

func TestPlatformLetterSpacingScalesWithFitToBox(t *testing.T) {
	d := newHeadlessPlatformDrawing()
	// At size 10 "ABCD" with 4 pt spacing is 36 pt wide; fitting it into 18 pt shrinks the glyphs and the spacing by the same factor.
	style := PlatformStyle{Font: core.Font{Size: 10}, LetterSpacing: 4, MaxWidth: 18, Wrap: WrapNone, FitToBox: true, MinScale: 0.1}
	if got := MeasurePlatform(d, "ABCD", style).Width; !(got <= 18) || !(got >= 12) {
		t.Fatalf("fitted width = %v, want within (12, 18]", got)
	}
	DrawPlatform(d, "ABCD", 0, 10, style)
	ops := fillTextOps(d)
	if len(ops) != 4 {
		t.Fatalf("fitted ops = %+v, want 4", ops)
	}
	// A glyph is 0.6 of the fitted size wide and the spacing 0.4 of it, so characters sit one fitted font size apart.
	size := float32(d.OpFont(&ops[0]).Size)
	if !(size < 10) || !(math.Abs(float64(ops[1].X-ops[0].X-size)) <= 1e-4) {
		t.Fatalf("fitted size %v, characters %v apart; want them one font size apart below 10", size, ops[1].X-ops[0].X)
	}
}
