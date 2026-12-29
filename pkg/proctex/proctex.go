// Package proctex is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
// Package proctex generates the base color textures that material files describe with resource.ProceduralTexture: checkers, color ramps and tileable noise.
//
// The output is byte-identical on every platform. Every intermediate float64 product is wrapped in an explicit float64 conversion, so the compiler cannot fuse it into an FMA instruction on arm64 and round it differently than amd64 does, and the only library math is math.Sqrt and math.Floor, which IEEE-754 rounds exactly.
package proctex

import (
	"image"
	"image/color"
	"math"
	"runtime"
	"sync"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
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

// linearToSRGBLUT maps bucket k = floor(l * 4096) to the exact 8-bit sRGB value
// for l = k / 4096. Because 1/4096 (0.00024414) is strictly smaller than the
// minimum gap between consecutive srgbToLinear entries (1/(255*12.92) ≈ 0.00030353),
// every l in [k/4096, (k+1)/4096) maps to either linearToSRGBLUT[k] or
// linearToSRGBLUT[k]+1, resolved with one exact distance comparison.
var linearToSRGBLUT = func() (t [4096]uint8) {
	c := 0
	for k := range t {
		l := float64(k) / 4096
		for c < 255 && l-srgbToLinear[c] > srgbToLinear[c+1]-l {
			c++
		}
		t[k] = uint8(c)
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
	if l <= 0 {
		return 0
	}
	if !(l < 1) {
		return 255
	}
	c := linearToSRGBLUT[int(l*4096)]
	if c < 255 && l-srgbToLinear[c] > srgbToLinear[c+1]-l {
		return c + 1
	}
	return c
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
	return color.NRGBA{
		R: linearToSRGB(mix(srgbToLinear[a.R], srgbToLinear[b.R], f)),
		G: linearToSRGB(mix(srgbToLinear[a.G], srgbToLinear[b.G], f)),
		B: linearToSRGB(mix(srgbToLinear[a.B], srgbToLinear[b.B], f)),
		A: uint8(mix(float64(a.A), float64(b.A), f) + 0.5),
	}
}

// Generate returns the image p describes, Size by Size pixels with non-premultiplied sRGB color. It returns p's validation error when p is not valid.
func Generate(p resource.ProceduralTexture) (*image.NRGBA, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	p = p.Resolved()
	var stopsBuf [8]color.NRGBA
	var stops []color.NRGBA
	if len(p.Colors) <= len(stopsBuf) {
		stops = stopsBuf[:len(p.Colors)]
	} else {
		stops = make([]color.NRGBA, len(p.Colors))
	}
	for i, s := range p.Colors {
		c, err := csscolor.Parse(s)
		if err != nil {
			return nil, err
		}
		stops[i] = color.NRGBA{R: uint8(c >> 24), G: uint8(c >> 16), B: uint8(c >> 8), A: uint8(c)}
	}
	size := p.Size
	out := image.NewNRGBA(image.Rect(0, 0, size, size))
	stride := out.Stride
	switch p.Kind {
	case "checker":
		cell := size / int(p.Scale)
		row0 := out.Pix[0:stride]
		for x := range size {
			c := stops[(x/cell)%2]
			off := x * 4
			row0[off] = c.R
			row0[off+1] = c.G
			row0[off+2] = c.B
			row0[off+3] = c.A
		}
		var row1 []byte
		if cell < size {
			row1 = out.Pix[cell*stride : (cell+1)*stride]
			for x := range size {
				c := stops[(x/cell+1)%2]
				off := x * 4
				row1[off] = c.R
				row1[off+1] = c.G
				row1[off+2] = c.B
				row1[off+3] = c.A
			}
		}
		for y := 1; y < size; y++ {
			if y == cell {
				continue
			}
			dst := out.Pix[y*stride : (y+1)*stride]
			if (y/cell)%2 == 0 {
				copy(dst, row0)
			} else {
				copy(dst, row1)
			}
		}

	case "gradient":
		switch p.Direction {
		case "horizontal":
			row0 := out.Pix[0:stride]
			denom := float64(size - 1)
			for x := range size {
				c := ramp(stops, float64(x)/denom)
				off := x * 4
				row0[off] = c.R
				row0[off+1] = c.G
				row0[off+2] = c.B
				row0[off+3] = c.A
			}
			for y := 1; y < size; y++ {
				copy(out.Pix[y*stride:(y+1)*stride], row0)
			}

		case "vertical":
			denom := float64(size - 1)
			for y := range size {
				c := ramp(stops, float64(y)/denom)
				row := out.Pix[y*stride : (y+1)*stride]
				row[0], row[1], row[2], row[3] = c.R, c.G, c.B, c.A
				for filled := 4; filled < stride; filled *= 2 {
					copy(row[filled:], row[:filled])
				}
			}

		case "radial":
			half := float64(size) / 2
			if size%2 == 0 {
				halfInt := size / 2
				for y := range halfInt {
					dy := float64(y) + 0.5 - half
					dy2 := float64(dy * dy)
					rowTop := out.Pix[y*stride : (y+1)*stride]
					for x := y; x < halfInt; x++ {
						dx := float64(x) + 0.5 - half
						t := min(math.Sqrt(float64(dx*dx)+dy2)/half, 1)
						c := ramp(stops, t)
						offL := x * 4
						rowTop[offL] = c.R
						rowTop[offL+1] = c.G
						rowTop[offL+2] = c.B
						rowTop[offL+3] = c.A
						offR := (size - 1 - x) * 4
						rowTop[offR] = c.R
						rowTop[offR+1] = c.G
						rowTop[offR+2] = c.B
						rowTop[offR+3] = c.A
						if x != y {
							rowT := out.Pix[x*stride : (x+1)*stride]
							offTL := y * 4
							rowT[offTL] = c.R
							rowT[offTL+1] = c.G
							rowT[offTL+2] = c.B
							rowT[offTL+3] = c.A
							offTR := (size - 1 - y) * 4
							rowT[offTR] = c.R
							rowT[offTR+1] = c.G
							rowT[offTR+2] = c.B
							rowT[offTR+3] = c.A
						}
					}
					copy(out.Pix[(size-1-y)*stride:(size-y)*stride], rowTop)
				}
			} else {
				for y := range size {
					dy := float64(y) + 0.5 - half
					dy2 := float64(dy * dy)
					row := out.Pix[y*stride : (y+1)*stride]
					for x := range size {
						dx := float64(x) + 0.5 - half
						t := min(math.Sqrt(float64(dx*dx)+dy2)/half, 1)
						c := ramp(stops, t)
						off := x * 4
						row[off] = c.R
						row[off+1] = c.G
						row[off+2] = c.B
						row[off+3] = c.A
					}
				}
			}
		}

	case "noise":
		n := random.NewNoise(p.Seed)
		cfg := random.FractalConfig{Octaves: p.Octaves}
		period := p.Scale
		sizeF := float64(size)
		renderRows := func(yStart, yEnd int) {
			for y := yStart; y < yEnd; y++ {
				v := float64(y) / sizeF
				sy := float64(v*period) + latticeOffsetY
				row := out.Pix[y*stride : (y+1)*stride]
				for x := range size {
					u := float64(x) / sizeF
					sx := float64(u*period) + latticeOffsetX
					c := ramp(stops, tileableFBM(n, cfg, sx, sy, u, v, period))
					off := x * 4
					row[off] = c.R
					row[off+1] = c.G
					row[off+2] = c.B
					row[off+3] = c.A
				}
			}
		}
		workers := runtime.GOMAXPROCS(0)
		if size >= 128 && workers > 1 {
			if workers > size {
				workers = size
			}
			var wg sync.WaitGroup
			wg.Add(workers)
			for w := range workers {
				yStart := w * size / workers
				yEnd := (w + 1) * size / workers
				go func() {
					defer wg.Done()
					renderRows(yStart, yEnd)
				}()
			}
			wg.Wait()
		} else {
			renderRows(0, size)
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
