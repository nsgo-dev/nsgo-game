package lights2d_test

import (
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/lights2d"
	"github.com/nsgo-dev/nsgo-game/pkg/softraster"
	"github.com/nsgo-dev/nsgo/core"
)

// TestLightsRasterizeAsEvaluated checks that softraster.RenderOps draws the falloff of point and spot lights that EvaluateAt computes.
func TestLightsRasterizeAsEvaluated(t *testing.T) {
	point := lights2d.NewLight(64, 64, 50, core.RGB(0xffc878))
	spot := lights2d.NewLight(64, 64, 50, core.RGB(0xffc878))
	spot.ConeAngle, spot.ConeSpread = 0.4, 1.6
	bounds := core.Bounds{Size: core.Size{Width: 128, Height: 128}}
	for _, tc := range []struct {
		name  string
		light *lights2d.Light
		// off is how far a channel may be from EvaluateAt: a gradient is straight between its stops, and each of a spotlight's 16 wedges is rounded to 8 bits.
		off float64
	}{{"point", point, 4}, {"spot", spot, 10}} {
		t.Run(tc.name, func(t *testing.T) {
			l := tc.light
			s := &lights2d.Scene{Lights: []*lights2d.Light{l}}
			var d core.Drawing
			s.Draw(&d, bounds)
			img := softraster.RenderOps(128, 128, &d, softraster.Options{Background: color.RGBA{A: 255}})
			axis := func(r float64) (int, int) {
				sin, cos := math.Sincos(float64(l.ConeAngle))
				return int(64 + r*cos), int(64 + r*sin)
			}
			for r := 1.0; r < 49; r += 4 {
				x, y := axis(r)
				got := img.RGBAAt(x, y)
				er, eg, eb := s.EvaluateAt(float32(x)+0.5, float32(y)+0.5)
				for i, c := range [3][2]float64{{float64(got.R), float64(er)}, {float64(got.G), float64(eg)}, {float64(got.B), float64(eb)}} {
					if !(math.Abs(c[0]-255*min(c[1], 1)) <= tc.off) {
						t.Errorf("channel %d at %g from the light = %g, want %.1f", i, r, c[0], 255*c[1])
					}
				}
			}
			cx, cy := axis(2)
			ex, ey := axis(47.5)
			if center, edge := img.RGBAAt(cx, cy), img.RGBAAt(ex, ey); !(center.R > 200 && edge.R < 20) {
				t.Errorf("red is %d at the center and %d at 95%% of the radius, want a falloff", center.R, edge.R)
			}
		})
	}
}
