package gamewidget_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo/core"
)

func TestLabelLetterSpacingAndLineHeightScale(t *testing.T) {
	t.Run("drawing measures and draws each character spaced", func(t *testing.T) {
		// The headless engine sets each character 0.6 of the font size wide (6 pt at size 10) and lines 1.2 of it (12 pt) apart.
		d := &core.Drawing{}
		lbl := &gamewidget.Label{Text: "ABC", Font: core.Font{Size: 10}, LetterSpacing: 2, LineHeightScale: 1.5}
		root := gamewidget.NewRoot(&gamewidget.Panel{Align: gamewidget.AlignStart, Child: lbl})
		root.Draw(d, core.Bounds{Size: core.Size{Width: 200, Height: 100}})
		if got := lbl.Bounds().Size; got.Width != 3*6+2*2 || got.Height != 18 {
			t.Fatalf("label size = %+v, want {22 18}", got)
		}
		var xs []float32
		for _, op := range d.Ops {
			if op.Kind == core.DrawFillText {
				xs = append(xs, op.X)
			}
		}
		if len(xs) != 3 || xs[1]-xs[0] != 8 || xs[2]-xs[1] != 8 {
			t.Fatalf("drawn character x = %v, want three characters 8 pt apart", xs)
		}
	})

	t.Run("custom measurer adds spacing per gap and scales with TextScale", func(t *testing.T) {
		th := gamewidget.DefaultTheme()
		th.TextMeasurer = func(s string, f core.Font) (float32, float32) {
			return float32(len([]rune(s))) * float32(f.Size) * 0.5, float32(f.Size)
		}
		var got gamewidget.TextDrawParams
		th.TextDrawer = func(_ *core.Drawing, p gamewidget.TextDrawParams) { got = p }
		th.TextScale = 2
		lbl := &gamewidget.Label{Text: "AB CD\nEF", Font: core.Font{Size: 10}, Wrap: text.WrapWord, LetterSpacing: 1, LineHeightScale: 2}
		root := gamewidget.NewRoot(&gamewidget.Panel{Align: gamewidget.AlignStart, Child: lbl})
		root.Theme = &th
		root.Draw(&core.Drawing{}, core.Bounds{Size: core.Size{Width: 400, Height: 400}})
		// At TextScale 2 the font is 20 pt (10 pt per character) and the spacing 2 pt: "AB CD" is 50 + 4*2 wide, and two 20 pt lines are twice as far apart.
		if size := lbl.Bounds().Size; size.Width != 58 || size.Height != 80 {
			t.Fatalf("label size = %+v, want {58 80}", size)
		}
		if got.LetterSpacing != 2 || got.LineHeightScale != 2 {
			t.Fatalf("TextDrawParams spacing = %v, %v; want 2, 2", got.LetterSpacing, got.LineHeightScale)
		}
	})
}
