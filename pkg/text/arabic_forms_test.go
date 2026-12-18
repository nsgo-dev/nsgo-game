package text_test

import (
	"image"
	"image/color"
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo/core"
)

// arabicTestFont is a bitmap font with one 8-point glyph for each of chars and, when withForms is true, for the presentation forms of its Arabic letters.
func arabicTestFont(chars string, withForms bool) *text.Font {
	f := &text.Font{Face: "arabic", Size: 16, LineHeight: 16, Base: 12, Pages: map[int]*sprite.Atlas{0: {Frames: map[string]sprite.Frame{}}}, Glyphs: map[rune]text.Glyph{}}
	runes := []rune(chars)
	if withForms {
		for _, form := range text.ArabicPresentationForms(chars) {
			runes = append(runes, form.Rune)
		}
	}
	for _, r := range runes {
		fr := sprite.Frame{Name: string(r), W: 8, H: 12, Width: 8, Height: 12}
		f.Pages[0].Frames[fr.Name] = fr
		f.Glyphs[r] = text.Glyph{ID: r, Frame: fr, XAdvance: 8}
	}
	return f
}

func layoutRunes(f *text.Font, s string, opts text.Options) []rune {
	var got []rune
	for _, p := range f.Layout(s, 0, 0, opts) {
		got = append(got, p.Rune)
	}
	return got
}

func TestArabicPresentationFormsOfChars(t *testing.T) {
	var got []rune
	for _, f := range text.ArabicPresentationForms("سلا") {
		got = append(got, f.Rune)
	}
	want := []rune{
		0xFE8D, 0xFE8E, // alef: isolated, final
		0xFEB1, 0xFEB2, 0xFEB3, 0xFEB4, // seen
		0xFEDD, 0xFEDE, 0xFEDF, 0xFEE0, // lam
		0xFEFB, 0xFEFC, // lam with alef: isolated, final
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ArabicPresentationForms = %U, want %U", got, want)
	}
	forms := text.ArabicPresentationForms("سلا")
	if f := forms[5]; f != (text.ArabicForm{Rune: 0xFEB4, Letters: "س", JoinsBefore: true, JoinsAfter: true}) {
		t.Fatalf("seen's medial form = %+v", f)
	}
	if f := forms[11]; f != (text.ArabicForm{Rune: 0xFEFC, Letters: "لا", JoinsBefore: true}) {
		t.Fatalf("the final lam-alef ligature = %+v", f)
	}
	if got := text.ArabicPresentationForms("ابc"); len(got) != 6 {
		t.Fatalf("without lam the forms of alef and beh are 6, got %+v", got)
	}
	if got := text.ArabicPresentationForms("Hello, שלום"); got != nil {
		t.Fatalf("no Arabic letters gives no forms, got %+v", got)
	}
}

func TestFontLayoutJoinsArabicLetters(t *testing.T) {
	const chars = "سلام بَ"
	tests := []struct {
		name string
		font *text.Font
		s    string
		want []rune // in visual order, left to right
	}{
		{"lam-alef ligature", arabicTestFont(chars, true), "سلام", []rune{0xFEE1, 0xFEFC, 0xFEB3}},
		{"marks are transparent", arabicTestFont(chars, true), "بَب", []rune{0xFE90, 0xFE91, 0x064E}},
		{"no forms in the font", arabicTestFont(chars, false), "سلام", []rune("مالس")},
		{"letters of other scripts break joining", arabicTestFont(chars+"x", true), "بxب", []rune{0xFE8F, 'x', 0xFE8F}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := layoutRunes(tt.font, tt.s, text.Options{}); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("Layout(%q) = %U, want %U", tt.s, got, tt.want)
			}
		})
	}
}

func TestFontLayoutArabicWithoutLigatureOrForms(t *testing.T) {
	f := arabicTestFont("سلام", true)
	delete(f.Glyphs, 0xFEFC)
	if got, want := layoutRunes(f, "سلام", text.Options{}), []rune{0xFEE1, 0xFE8E, 0xFEE0, 0xFEB3}; !reflect.DeepEqual(got, want) {
		t.Fatalf("without the ligature, lam is medial and alef final: got %U, want %U", got, want)
	}
	// A lam whose medial form the font lacks joins neither neighbor, so seen before it and alef after it draw isolated rather than reach toward a lam that does not reach back.
	delete(f.Glyphs, 0xFEE0)
	if got, want := layoutRunes(f, "سلام", text.Options{}), []rune{0xFEE1, 0xFE8D, 0x0644, 0xFEB1}; !reflect.DeepEqual(got, want) {
		t.Fatalf("without lam's medial form: got %U, want %U", got, want)
	}
}

func TestFontWrappedArabicJoinsWithinEachLine(t *testing.T) {
	f := arabicTestFont("ب ", true)
	opts := text.Options{MaxWidth: 20, Direction: text.DirectionRTL}
	var lines [2][]rune
	for _, p := range f.Layout("بب بب", 0, 0, opts) {
		if p.Rune != ' ' {
			lines[p.Line] = append(lines[p.Line], p.Rune)
		}
	}
	for i, got := range lines {
		if want := []rune{0xFE90, 0xFE91}; !reflect.DeepEqual(got, want) {
			t.Fatalf("line %d = %U, want %U", i, got, want)
		}
	}
}

func TestRichLayoutJoinsArabicAcrossStylesAndKeepsRevealUnits(t *testing.T) {
	f := arabicTestFont("سلام", true)
	layout := text.LayoutRich(f, text.ParseRich("[color=#ff0000]س[/color]لام"), text.RichOptions{})
	if got, want := layout.TotalUnits, 4; got != want {
		t.Fatalf("TotalUnits = %d, want %d", got, want)
	}
	type placed struct {
		r     rune
		index int
	}
	var got []placed
	for _, p := range layout.Placements {
		got = append(got, placed{p.Rune, p.Index})
	}
	// The ligature draws at lam's reveal index; alef's index has no placement.
	want := []placed{{0xFEE1, 3}, {0xFEFC, 1}, {0xFEB3, 0}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("placements = %+v, want %+v", got, want)
	}
	if layout.Placements[2].Style.Color == layout.Placements[0].Style.Color {
		t.Fatalf("the red seen lost its color: %+v", layout.Placements)
	}
	if w := float32(layout.Size.Width); w != 24 {
		t.Fatalf("width = %v, want 24 (three glyphs)", w)
	}
}

func TestBitmapTypewriterRevealsArabicFromRight(t *testing.T) {
	f := arabicTestFont("سلام", true)
	img := image.NewRGBA(image.Rect(0, 0, 8, 12))
	img.SetRGBA(0, 0, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	f.Pages[0].Image = core.ImageSource{Pixels: img, Size: core.Size{Width: 8, Height: 12}}

	tw := text.NewTypewriterString("سلام", 10)
	drawXPositions := func(d *core.Drawing) []float32 {
		var xs []float32
		for i := range d.Ops {
			op := &d.Ops[i]
			switch op.Kind {
			case core.DrawImage:
				xs = append(xs, op.X)
			case core.DrawAtlas:
				for _, s := range d.AtlasSprites(op) {
					xs = append(xs, s.Transform.TX)
				}
			}
		}
		return xs
	}

	// Step 1 reveals seen (index 0), which sits rightmost at X=16.
	tw.Update(0.11)
	d := &core.Drawing{}
	tw.Draw(d, f, core.Point{}, text.RichOptions{})
	if got, want := drawXPositions(d), []float32{16}; !reflect.DeepEqual(got, want) {
		t.Fatalf("after 1 step drew at X=%v, want %v (rightmost seen)", got, want)
	}

	// Step 2 reveals lam (index 1, drawn as lam-alef ligature at X=8).
	tw.Update(0.11)
	d = &core.Drawing{}
	tw.Draw(d, f, core.Point{}, text.RichOptions{})
	if got, want := drawXPositions(d), []float32{8, 16}; !reflect.DeepEqual(got, want) {
		t.Fatalf("after 2 steps drew at X=%v, want %v (ligature + seen)", got, want)
	}

	// Steps 3-4 reveal alef (ligated, no extra draw) and meem (index 3 at X=0).
	tw.Update(0.22)
	d = &core.Drawing{}
	tw.Draw(d, f, core.Point{}, text.RichOptions{})
	if got, want := drawXPositions(d), []float32{0, 8, 16}; !reflect.DeepEqual(got, want) {
		t.Fatalf("after 4 steps drew at X=%v, want %v (full word)", got, want)
	}
}
