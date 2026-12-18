package softraster_test

import (
	"image/color"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/softraster"
	"github.com/nsgo-dev/nsgo/core"
)

func TestRenderRGBAFillsRectOverBackground(t *testing.T) {
	var d core.Drawing
	d.SetFillColor(core.RGB(0xff0000)).FillRect(2, 2, 4, 4)
	img, err := softraster.RenderRGBA(&d, 8, 8, core.RGB(0x0000ff))
	if err != nil {
		t.Fatalf("RenderRGBA: %v", err)
	}
	if got := img.RGBAAt(3, 3); got != (color.RGBA{R: 255, A: 255}) {
		t.Errorf("inside the rect = %v, want red", got)
	}
	if got := img.RGBAAt(0, 0); got != (color.RGBA{B: 255, A: 255}) {
		t.Errorf("outside the rect = %v, want the blue background", got)
	}
}

func TestRenderRGBARefusesBadSizes(t *testing.T) {
	for _, size := range [][2]int{{0, 8}, {8, -1}, {softraster.MaxSide + 1, 1}, {4097, 4096}} {
		if _, err := softraster.RenderRGBA(&core.Drawing{}, size[0], size[1], 0); err == nil {
			t.Errorf("RenderRGBA(%dx%d) succeeded, want an error", size[0], size[1])
		}
	}
}

func TestRasterizeCountsSkippedOps(t *testing.T) {
	var d core.Drawing
	d.SetFillColor(core.RGB(0xffffff)).FillText("hi", 1, 1, core.Font{Size: 8})
	_, skipped := softraster.Rasterize(&d, 8, 8, 0)
	if skipped.Ops[core.DrawFillText.String()] != 1 {
		t.Errorf("Skipped.Ops = %v, want one FillText", skipped.Ops)
	}
}

func TestRenderOpsDrawsTextAndBackground(t *testing.T) {
	var d core.Drawing
	d.SetFillColor(core.RGB(0xffffff)).FillText("H", 2, 12, core.Font{Size: 12})
	bg := color.RGBA{R: 16, G: 20, B: 31, A: 255}
	img := softraster.RenderOps(16, 16, &d, softraster.Options{Background: bg})
	lit := 0
	for y := range 16 {
		for x := range 16 {
			if img.RGBAAt(x, y) != bg {
				lit++
			}
		}
	}
	if lit == 0 {
		t.Error("RenderOps drew no text pixels")
	}
	if empty := softraster.RenderOps(0, 4, &d, softraster.Options{}); !empty.Bounds().Empty() {
		t.Errorf("RenderOps(0x4) bounds = %v, want empty", empty.Bounds())
	}
}
