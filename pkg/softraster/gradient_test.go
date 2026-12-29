package softraster_test

import (
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/softraster"
	"github.com/nsgo-dev/nsgo/core"
)

func grayStops(from, to uint8) []core.GradientStop {
	gray := func(v uint8) core.Color { return core.RGB(uint32(v) * 0x010101) }
	return []core.GradientStop{{Color: gray(from)}, {Offset: 1, Color: gray(to)}}
}

// wantGray fails unless every pixel of img is the opaque gray want gives, within one step of rounding, or transparent where want is negative.
func wantGray(t *testing.T, img *image.RGBA, want func(x, y float64) float64) {
	t.Helper()
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			got, w := img.RGBAAt(x, y), want(float64(x)+0.5, float64(y)+0.5)
			if w < 0 {
				if got != (color.RGBA{}) {
					t.Fatalf("pixel %d,%d = %v, want it transparent", x, y, got)
				}
				continue
			}
			if got.A != 255 || got.R != got.G || got.G != got.B || !(math.Abs(float64(got.R)-w) <= 1) {
				t.Fatalf("pixel %d,%d = %v, want gray %.1f", x, y, got, w)
			}
		}
	}
}

func TestRenderOpsGradientKinds(t *testing.T) {
	const size = 32
	pad := func(v float64) float64 { return 255 * min(max(v, 0), 1) }
	spread := func(g *core.CanvasGradient, s core.GradientSpread) *core.CanvasGradient {
		g.Spread = s
		return g
	}
	for _, tc := range []struct {
		name string
		g    *core.CanvasGradient
		want func(x, y float64) float64
	}{
		{"linear", core.CanvasLinear(8, 0, 24, 0, grayStops(0, 255)...), func(x, y float64) float64 { return pad((x - 8) / 16) }},
		{"diagonal", core.CanvasLinear(0, 0, 32, 32, grayStops(0, 255)...), func(x, y float64) float64 { return pad((x + y) / 64) }},
		{"reflect", spread(core.CanvasLinear(0, 0, 8, 0, grayStops(0, 255)...), core.SpreadReflect), func(x, y float64) float64 {
			return pad(1 - math.Abs(math.Mod(x/8, 2)-1))
		}},
		{"repeat", spread(core.CanvasLinear(0, 0, 8, 0, grayStops(0, 255)...), core.SpreadRepeat), func(x, y float64) float64 { return pad(math.Mod(x/8, 1)) }},
		{"radial", core.CanvasRadial(16, 16, 0, 16, 16, 16, grayStops(255, 0)...), func(x, y float64) float64 { return pad(1 - math.Hypot(x-16, y-16)/16) }},
		{"ring", core.CanvasRadial(16, 16, 4, 16, 16, 12, grayStops(255, 0)...), func(x, y float64) float64 { return pad(1 - (math.Hypot(x-16, y-16)-4)/8) }},
		// Two circles of one radius sweep a band and leave the rest unpainted.
		{"band", core.CanvasRadial(8, 16, 4, 24, 16, 4, grayStops(255, 0)...), func(x, y float64) float64 {
			h := 16 - (y-16)*(y-16)
			if h < 0 {
				return -1
			}
			return pad(1 - (x-8+math.Sqrt(h))/16)
		}},
		{"conic", core.CanvasConic(math.Pi/2, 16, 16, grayStops(0, 255)...), func(x, y float64) float64 {
			a := math.Atan2(y-16, x-16) - math.Pi/2
			if a < 0 {
				a += 2 * math.Pi
			}
			return pad(a / (2 * math.Pi))
		}},
		{"linear without a length", core.CanvasLinear(8, 8, 8, 8, grayStops(255, 255)...), func(x, y float64) float64 { return -1 }},
		{"radial between equal circles", core.CanvasRadial(8, 8, 4, 8, 8, 4, grayStops(255, 255)...), func(x, y float64) float64 { return -1 }},
		{"without stops", core.CanvasLinear(0, 0, 8, 0), func(x, y float64) float64 { return -1 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var d core.Drawing
			d.SetFillGradient(tc.g).FillRect(0, 0, size, size)
			wantGray(t, softraster.RenderOps(size, size, &d, softraster.Options{}), tc.want)
		})
	}
}

// TestRenderOpsGradientSpace checks that a gradient lies in the coordinates its shape is drawn in, through its own transform and the canvas's, in an offscreen canvas and under a composite mode drawn by way of a second image.
func TestRenderOpsGradientSpace(t *testing.T) {
	ramp := func() *core.CanvasGradient { return core.CanvasLinear(0, 0, 8, 0, grayStops(0, 255)...) }
	want := func(x, y float64) float64 {
		if x < 4 || x >= 20 {
			return -1
		}
		return 255 * (x - 4) / 16
	}
	for name, draw := range map[string]func(d *core.Drawing){
		"canvas transform": func(d *core.Drawing) {
			d.Translate(4, 0).Scale(2, 1).SetFillGradient(ramp()).FillRect(0, 0, 8, 8)
		},
		"gradient transform": func(d *core.Drawing) {
			g := ramp()
			g.Transform = [6]float32{2, 0, 0, 1, 4, 0}
			d.SetFillGradient(g).FillRect(4, 0, 16, 8)
		},
		"polygon": func(d *core.Drawing) {
			d.Translate(4, 0).Scale(2, 1).SetFillGradient(ramp()).BeginPath().MoveTo(0, 0).LineTo(8, 0).LineTo(8, 8).LineTo(0, 8).ClosePath().Fill()
		},
		"stroke": func(d *core.Drawing) {
			d.Translate(4, 0).Scale(2, 2).SetStrokeGradient(ramp()).SetLineWidth(8).BeginPath().Rect(4, 0, 0, 4).Stroke()
		},
		"copy inside a clip": func(d *core.Drawing) {
			d.BeginPath().Rect(4, 0, 16, 8).Clip()
			d.Translate(4, 0).Scale(2, 1).SetComposite(core.CompositeCopy).SetFillGradient(ramp()).FillRect(0, 0, 8, 8)
		},
		"offscreen at twice the scale": func(d *core.Drawing) {
			var in core.Drawing
			in.SetFillGradient(ramp()).FillRect(0, 0, 8, 4)
			d.DrawImageIn(core.ImageSource{Offscreen: &core.OffscreenCanvas{Drawing: &in, Size: core.Size{Width: 8, Height: 4}, Scale: 2}}, 4, 0, 16, 8)
		},
	} {
		t.Run(name, func(t *testing.T) {
			var d core.Drawing
			draw(&d)
			wantGray(t, softraster.RenderOps(24, 8, &d, softraster.Options{}), want)
		})
	}
}

// TestRenderOpsGradientState checks that a fill color replaces a gradient, that Restore brings it back, and that the global alpha and transparent stops apply.
func TestRenderOpsGradientState(t *testing.T) {
	white := core.RGB(0xffffff)
	fade := core.CanvasLinear(0, 0, 16, 0, core.GradientStop{Color: core.RGBA(0xffffff, 0)}, core.GradientStop{Offset: 1, Color: white})
	var d core.Drawing
	d.SetFillGradient(fade).Save()
	d.SetFillColor(white).FillRect(0, 0, 16, 1)
	d.Restore().FillRect(0, 1, 16, 1)
	d.SetAlpha(0.5).FillRect(0, 2, 16, 1)
	img := softraster.RenderOps(16, 3, &d, softraster.Options{Background: color.RGBA{A: 255}})
	for x := range 16 {
		ramp := 255 * (float64(x) + 0.5) / 16
		for y, want := range []float64{255, ramp, ramp / 2} {
			if got := img.RGBAAt(x, y); !(math.Abs(float64(got.R)-want) <= 1) {
				t.Errorf("pixel %d,%d = %v, want gray %.1f", x, y, got, want)
			}
		}
	}
}

func TestRenderOpsGradientText(t *testing.T) {
	var d core.Drawing
	d.SetFillGradient(core.CanvasLinear(0, 0, 0, 16, core.GradientStop{Color: core.RGB(0xff0000)}, core.GradientStop{Offset: 1, Color: core.RGB(0x0000ff)}))
	d.FillText("H", 2, 12, core.Font{Size: 12})
	img := softraster.RenderOps(16, 16, &d, softraster.Options{})
	lit := 0
	for y := range 16 {
		for x := range 16 {
			got := img.RGBAAt(x, y)
			if got == (color.RGBA{}) {
				continue
			}
			lit++
			blue := 255 * (float64(y) + 0.5) / 16
			if !(math.Abs(float64(got.B)-blue) <= 1) || !(math.Abs(float64(got.R)-(255-blue)) <= 1) {
				t.Errorf("text pixel %d,%d = %v, want blue %.1f and red the rest", x, y, got, blue)
			}
		}
	}
	if lit == 0 {
		t.Error("no text pixels")
	}
}
