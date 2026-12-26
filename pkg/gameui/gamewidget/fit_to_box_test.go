package gamewidget_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo/core"
)

func TestLabelAndButtonFitToBoxAutoShrinkAndOverrun(t *testing.T) {
	t.Run("Label FitToBox shrinks overflowing text to fit fixed box", func(t *testing.T) {
		d := &core.Drawing{}
		lbl := &gamewidget.Label{
			Text:     "Einstellungen speichern",
			Font:     core.Font{Size: 20},
			Width:    120,
			Height:   30,
			FitToBox: true,
			MinScale: 0.25,
		}
		root := gamewidget.NewRoot(&gamewidget.Panel{Width: 120, Height: 30, Child: lbl})
		root.Draw(d, core.Bounds{Size: core.Size{Width: 120, Height: 30}})

		var drawnSize core.Points
		for _, op := range d.Ops {
			if op.Kind == core.DrawFillText && d.OpText(&op) == lbl.Text {
				drawnSize = d.OpFont(&op).Size
				break
			}
		}
		if !(drawnSize > 0) || !(drawnSize < 20) {
			t.Fatalf("expected Label FitToBox to shrink font size below 20, got %v", drawnSize)
		}
		measuredW := d.MeasureText(lbl.Text, core.Font{Size: drawnSize})
		if !(measuredW <= 120.5) {
			t.Fatalf("shrunk label text width %v exceeds box width 120", measuredW)
		}
	})

	t.Run("Button FitToBox falls back to OverrunEllipsis at MinScale", func(t *testing.T) {
		d := &core.Drawing{}
		btn := &gamewidget.Button{
			Text:     "A very long localized button caption that still overflows at min scale",
			Font:     core.Font{Size: 20},
			Width:    100,
			Height:   36,
			FitToBox: true,
			MinScale: 0.5,
			Overrun:  text.OverrunEllipsis,
		}
		root := gamewidget.NewRoot(&gamewidget.Panel{Width: 100, Height: 36, Child: btn})
		root.Draw(d, core.Bounds{Size: core.Size{Width: 100, Height: 36}})

		found := false
		for _, op := range d.Ops {
			if op.Kind == core.DrawFillText {
				found = true
				if !(math.Abs(float64(d.OpFont(&op).Size-10)) <= 0.2) {
					t.Fatalf("expected button font size at MinScale 0.5 -> 10pt, got %v", d.OpFont(&op).Size)
				}
				if len(d.OpText(&op)) == 0 || d.OpText(&op)[len(d.OpText(&op))-len("…"):] != "…" {
					t.Fatalf("expected OverrunEllipsis fallback at MinScale, got %q", d.OpText(&op))
				}
			}
		}
		if !found {
			t.Fatal("expected Button FitToBox to emit DrawFillText op")
		}
	})

	t.Run("RichLabel supports AlignJustify and FitToBox", func(t *testing.T) {
		d := &core.Drawing{}
		rl := &gamewidget.RichLabel{
			Markup:   "One [link=two]Two[/link] Three Four Five Six",
			Font:     core.Font{Size: 16},
			Align:    text.AlignJustify,
			FitToBox: true,
			MinScale: 0.3,
			Width:    120,
			Height:   28,
		}
		root := gamewidget.NewRoot(&gamewidget.Panel{Width: 120, Height: 28, Child: rl})
		root.Draw(d, core.Bounds{Size: core.Size{Width: 120, Height: 28}})
		if len(rl.Links) != 1 {
			t.Fatalf("RichLabel links = %d, want 1", len(rl.Links))
		}
		var maxFont core.Points
		for _, op := range d.Ops {
			if op.Kind == core.DrawFillText && (math.IsNaN(float64(d.OpFont(&op).Size)) || d.OpFont(&op).Size > maxFont) {
				maxFont = d.OpFont(&op).Size
			}
		}
		if !(maxFont > 0) || !(maxFont < 16) {
			t.Fatalf("expected RichLabel FitToBox to shrink below 16pt, got %v", maxFont)
		}
	})

	t.Run("FitToBox clamps explicit MaxHeight against smaller innerH and measures newline strings with WrapNone", func(t *testing.T) {
		d := &core.Drawing{}
		// Explicit MaxHeight=200 exceeds widget Height=24; FitToBox must clamp to innerH=24.
		lbl := &gamewidget.Label{
			Text:      "Line1\nLine2\nLine3",
			Font:      core.Font{Size: 16},
			Width:     160,
			Height:    24,
			MaxHeight: 200,
			FitToBox:  true,
			MinScale:  0.2,
		}
		root := gamewidget.NewRoot(&gamewidget.Panel{Width: 160, Height: 24, Child: lbl})
		root.Draw(d, core.Bounds{Size: core.Size{Width: 160, Height: 24}})
		var drawnSize core.Points
		for _, op := range d.Ops {
			if op.Kind == core.DrawFillText {
				drawnSize = d.OpFont(&op).Size
				break
			}
		}
		// 3 lines at 16pt would be ~57.6pt > 24pt, so font size must shrink well below 10pt!
		if !(drawnSize > 0) || !(drawnSize < 10) {
			t.Fatalf("expected clamped FitToBox on 3-line label to shrink below 10pt, got %v", drawnSize)
		}

		// Measure multi-line label with explicit '\n' and WrapNone must reflect 3 lines of height.
		ml := &gamewidget.Label{
			Text: "A\nB\nC",
			Font: core.Font{Size: 16},
		}
		mlRoot := gamewidget.NewRoot(&gamewidget.VBox{Children: []gamewidget.Widget{ml}})
		mlRoot.Layout(core.Bounds{Size: core.Size{Width: 200, Height: 200}})
		if !(ml.Bounds().Size.Height >= 40) {
			t.Fatalf("3-line explicit-newline label measured height = %v, want >= 40", ml.Bounds().Size.Height)
		}
	})
}
