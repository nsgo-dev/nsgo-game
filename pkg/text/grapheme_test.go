package text_test

import (
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/text"
)

func TestGraphemeClustersKeepUnicodeSequencesTogether(t *testing.T) {
	got := text.GraphemeClusters("e\u0301👩‍💻🇯🇵")
	want := []string{"e\u0301", "👩‍💻", "🇯🇵"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("GraphemeClusters() = %#v, want %#v", got, want)
	}
}

func TestTypewriterRevealsGraphemeClusters(t *testing.T) {
	tw := text.NewTypewriterString("e\u0301👩‍💻!", 10)
	if got, want := tw.TotalCount(), 3; got != want {
		t.Fatalf("TotalCount() = %d, want %d", got, want)
	}
	tw.Update(0.11)
	if got, want := tw.VisibleCount(), 1; got != want {
		t.Fatalf("VisibleCount() after first step = %d, want %d", got, want)
	}
	tw.Update(0.11)
	if got, want := tw.VisibleCount(), 2; got != want {
		t.Fatalf("VisibleCount() after second step = %d, want %d", got, want)
	}
}

func TestRichLayoutReordersRTLLineByClusters(t *testing.T) {
	font := &text.Font{LineHeight: 10, Base: 8, Glyphs: map[rune]text.Glyph{}}
	for _, r := range "abc אבג" {
		font.Glyphs[r] = text.Glyph{ID: r, Frame: sprite.Frame{W: 1, H: 1}, XAdvance: 1}
	}
	layout := text.LayoutRich(font, text.ParseRich("abc אבג"), text.RichOptions{Direction: text.DirectionRTL})
	var got []rune
	for _, p := range layout.Placements {
		got = append(got, p.Rune)
	}
	want := []rune("גבא abc")
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("RTL placements = %q, want %q", string(got), string(want))
	}
}

func TestRichLayoutRTLKeepsEachTokensIndexStyleAndMirrorsBrackets(t *testing.T) {
	font := &text.Font{LineHeight: 10, Base: 8, Glyphs: map[rune]text.Glyph{}}
	for _, r := range "אב ()abc" {
		font.Glyphs[r] = text.Glyph{ID: r, Frame: sprite.Frame{W: 1, H: 1}, XAdvance: 1}
	}
	// Logical "אבא": the first alef is red, so the rightmost glyph must be red and carry reveal index 0.
	layout := text.LayoutRich(font, text.ParseRich("[color=#ff0000]א[/color]בא"), text.RichOptions{Direction: text.DirectionRTL})
	if len(layout.Placements) != 3 {
		t.Fatalf("placements = %d, want 3", len(layout.Placements))
	}
	var gotIdx []int
	for _, p := range layout.Placements {
		gotIdx = append(gotIdx, p.Index)
	}
	if want := []int{2, 1, 0}; !reflect.DeepEqual(gotIdx, want) {
		t.Fatalf("visual reveal indices = %v, want %v", gotIdx, want)
	}
	if first, last := layout.Placements[0], layout.Placements[2]; last.Style.Color == first.Style.Color || !(last.X >= first.X) {
		t.Fatalf("the red logical-first alef is not the rightmost glyph: %+v", layout.Placements)
	}

	layout = text.LayoutRich(font, text.ParseRich("אב (abc)"), text.RichOptions{Direction: text.DirectionRTL})
	var got []rune
	for _, p := range layout.Placements {
		got = append(got, p.Rune)
	}
	if want := []rune("(abc) בא"); !reflect.DeepEqual(got, want) {
		t.Fatalf("RTL placements with brackets = %q, want %q", string(got), string(want))
	}
}
