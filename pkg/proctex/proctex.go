// Package proctex is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
// Package proctex generates the base color textures that material files describe with resource.ProceduralTexture: checkers, color ramps and tileable noise.
//
// The output is byte-identical on every platform. Every intermediate float64 product is wrapped in an explicit float64 conversion, so the compiler cannot fuse it into an FMA instruction on arm64 and round it differently than amd64 does, and the only library math is math.Sqrt and math.Floor, which IEEE-754 rounds exactly.
package proctex

import (
	"image"
	"image/color"
	"math"
	"sort"

	"github.com/nsgo-dev/game/pkg/random"
	"github.com/nsgo-dev/game/pkg/resource"
	"github.com/nsgo-dev/nsgo/core"
)

// srgbToLinear holds the linear-light value of each 8-bit sRGB channel value, strictly increasing from 0 to 1.
var srgbToLinear = func() (t [256]float64) {
	for c := range t {
		v := float64(c) / 255
		if v <= 0.04045 {
			t[c] = v / 12.92
			continue
		}
		x := (v + 0.055) / 1.055
		t[c] = float64(float64(x*x) * fifthRoot(float64(x*x)))
	}
	return t
}()

// fifthRoot returns x to the power 0.2, for x in (0, 1], through Newton's method on y^5 = x; srgbToLinear takes it of v*v, so v*v*fifthRoot(v*v) is v to the power 2.4.
func fifthRoot(x float64) float64 {
	y := math.Sqrt(x)
	for range 40 {
		y2 := float64(y * y)
		y4 := float64(y2 * y2)
		y = (float64(4*y) + x/y4) / 5
	}
	return y
}

// linearToSRGB returns the 8-bit sRGB value whose linear-light value is nearest l; ties go to the darker value.
func linearToSRGB(l float64) uint8 {
	c := sort.SearchFloat64s(srgbToLinear[:], l)
	if c == 0 {
		return 0
	}
	if c == len(srgbToLinear) {
		return 255
	}
	if l-srgbToLinear[c-1] <= srgbToLinear[c]-l {
		return uint8(c - 1)
	}
	return uint8(c)
}

// mix returns a*(1-f) + b*f with each product rounded on its own.
func mix(a, b, f float64) float64 {
	return float64(a*(1-f)) + float64(b*f)
}

// ramp maps t in [0, 1] onto evenly spaced color stops, interpolating color in linear light and alpha as it is.
func ramp(stops []color.NRGBA, t float64) color.NRGBA {
	pos := float64(t * float64(len(stops)-1))
	i := int(pos)
	if i < 0 {
		i = 0
	} else if i >= len(stops)-1 {
		i = len(stops) - 2
	}
	f := pos - float64(i)
	a, b := stops[i], stops[i+1]
	ch := func(x, y uint8) uint8 { return linearToSRGB(mix(srgbToLinear[x], srgbToLinear[y], f)) }
	return color.NRGBA{
		R: ch(a.R, b.R),
		G: ch(a.G, b.G),
		B: ch(a.B, b.B),
		A: uint8(mix(float64(a.A), float64(b.A), f) + 0.5),
	}
}

// Generate returns the image p describes, Size by Size pixels with non-premultiplied sRGB color. It returns p's validation error when p is not valid.
func Generate(p resource.ProceduralTexture) (*image.NRGBA, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	p = p.Resolved()
	stops := make([]color.NRGBA, len(p.Colors))
	for i, s := range p.Colors {
		c, err := core.ParseColor(s)
		if err != nil {
			return nil, err
		}
		stops[i] = color.NRGBA{R: uint8(c >> 24), G: uint8(c >> 16), B: uint8(c >> 8), A: uint8(c)}
	}
	size := p.Size
	out := image.NewNRGBA(image.Rect(0, 0, size, size))
	switch p.Kind {
	case "checker":
		cell := size / int(p.Scale)
		for y := range size {
			for x := range size {
				out.SetNRGBA(x, y, stops[(x/cell+y/cell)%2])
			}
		}
	case "gradient":
		half := float64(size) / 2
		for y := range size {
			for x := range size {
				var t float64
				switch p.Direction {
				case "horizontal":
					t = float64(x) / float64(size-1)
				case "vertical":
					t = float64(y) / float64(size-1)
				case "radial":
					dx, dy := float64(x)+0.5-half, float64(y)+0.5-half
					t = min(math.Sqrt(float64(dx*dx)+float64(dy*dy))/half, 1)
				}
				out.SetNRGBA(x, y, ramp(stops, t))
			}
		}
	case "noise":
		n := random.NewNoise(p.Seed)
		cfg := random.FractalConfig{Octaves: p.Octaves}
		period := p.Scale
		for y := range size {
			v := float64(y) / float64(size)
			sy := float64(v*period) + latticeOffsetY
			for x := range size {
				u := float64(x) / float64(size)
				sx := float64(u*period) + latticeOffsetX
				out.SetNRGBA(x, y, ramp(stops, tileableFBM(n, cfg, sx, sy, u, v, period)))
			}
		}
	}
	return out, nil
}

// latticeOffsetX and latticeOffsetY shift the noise samples off the integer lattice lines, where the texture's wrap edges would otherwise fall and where simplex noise changes faster than between them, so the wrap edges look like any other column and row.
const (
	latticeOffsetX = 0.2137
	latticeOffsetY = 0.3711
)

// tileableFBM returns fractal noise at (sx, sy) mapped to [0, 1] that repeats every period along both axes: it blends four samples one period apart, weighted by the pixel's position u, v in [0, 1) across the texture, so the left edge continues the right one and the top edge the bottom one. The blend is divided by the root of its summed squared weights so the middle of the texture keeps the contrast of its edges.
func tileableFBM(n *random.Noise, cfg random.FractalConfig, sx, sy, u, v, period float64) float64 {
	w00 := float64((1 - u) * (1 - v))
	w10 := float64(u * (1 - v))
	w01 := float64((1 - u) * v)
	w11 := float64(u * v)
	sum := float64(w00*n.FBM2D(sx, sy, cfg)) +
		float64(w10*n.FBM2D(sx-period, sy, cfg)) +
		float64(w01*n.FBM2D(sx, sy-period, cfg)) +
		float64(w11*n.FBM2D(sx-period, sy-period, cfg))
	norm := math.Sqrt(float64(w00*w00) + float64(w10*w10) + float64(w01*w01) + float64(w11*w11))
	return min(max((sum/norm+1)/2, 0), 1)
}
