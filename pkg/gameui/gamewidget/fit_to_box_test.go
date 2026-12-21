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
			if op.Kind == core.DrawFillText && op.Text == lbl.Text {
				drawnSize = op.Font.Size
				break
			}
		}
		if drawnSize <= 0 || drawnSize >= 20 {
			t.Fatalf("expected Label FitToBox to shrink font size below 20, got %v", drawnSize)
		}
		measuredW := d.MeasureText(lbl.Text, core.Font{Size: drawnSize})
		if measuredW > 120.5 {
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
				if math.Abs(float64(op.Font.Size-10)) > 0.2 {
					t.Fatalf("expected button font size at MinScale 0.5 -> 10pt, got %v", op.Font.Size)
				}
				if len(op.Text) == 0 || op.Text[len(op.Text)-len("…"):] != "…" {
					t.Fatalf("expected OverrunEllipsis fallback at MinScale, got %q", op.Text)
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
			if op.Kind == core.DrawFillText && op.Font.Size > maxFont {
				maxFont = op.Font.Size
			}
		}
		if maxFont <= 0 || maxFont >= 16 {
			t.Fatalf("expected RichLabel FitToBox to shrink below 16pt, got %v", maxFont)
		}
	})
}
