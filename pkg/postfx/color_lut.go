package postfx

import (
	"fmt"
	"image"
	"image/color"
	"math"

	"github.com/nsgo-dev/nsgo/core"
)

// ColorLUTLayout identifies the 2D packing of a 3D color lookup table texture.
type ColorLUTLayout uint8

const (
	// ColorLUTAuto selects Strip or Hald layout from texture dimensions.
	ColorLUTAuto ColorLUTLayout = iota
	// ColorLUTStrip is a horizontal N*N by N strip (for example 256x16 or 1024x32),
	// where blue slice b occupies columns [b*N, b*N+N-1], red is x-offset within the slice, and green is y.
	ColorLUTStrip
	// ColorLUTHald is a square L^3 by L^3 Hald CLUT (for example 64x64 for level 4 or 512x512 for level 8),
	// with cube side N = L*L and linear index r + g*N + b*N*N laid out row-major.
	ColorLUTHald
)

const (
	lutMinStripSize = 2
	lutMaxStripSize = 64
	lutMinHaldLevel = 2
	lutMaxHaldLevel = 16
)

// ValidateColorLUT checks whether img has valid 2D horizontal strip (N*N x N, 2 <= N <= 64)
// or Hald CLUT (L^3 x L^3, 2 <= L <= 16) dimensions, returning its detected layout and 3D cube side N.
func ValidateColorLUT(img image.Image) (layout ColorLUTLayout, cubeSize int, err error) {
	if img == nil {
		return ColorLUTAuto, 0, fmt.Errorf("postfx: color LUT image is nil")
	}
	b := img.Bounds()
	return validateColorLUTDims(b.Dx(), b.Dy())
}

func validateColorLUTDims(w, h int) (ColorLUTLayout, int, error) {
	if w <= 0 || h <= 0 {
		return ColorLUTAuto, 0, fmt.Errorf("postfx: color LUT image has empty dimensions %dx%d", w, h)
	}
	if h >= lutMinStripSize && h <= lutMaxStripSize && w == h*h {
		return ColorLUTStrip, h, nil
	}
	if w == h {
		for l := lutMinHaldLevel; l <= lutMaxHaldLevel; l++ {
			if l*l*l == w {
				return ColorLUTHald, l * l, nil
			}
		}
	}
	return ColorLUTAuto, 0, fmt.Errorf("postfx: invalid color LUT dimensions %dx%d (want N*N x N strip with 2<=N<=64 or L^3 x L^3 Hald CLUT with 2<=L<=16)", w, h)
}

// IdentityStripLUT builds an identity 2D horizontal strip LUT of size (cubeSize*cubeSize) x cubeSize
// (for example IdentityStripLUT(16) returns a 256x16 image; cubeSize is clamped to [2, 64]).
func IdentityStripLUT(cubeSize int) *image.RGBA {
	if cubeSize < lutMinStripSize {
		cubeSize = lutMinStripSize
	} else if cubeSize > lutMaxStripSize {
		cubeSize = lutMaxStripSize
	}
	w, h := cubeSize*cubeSize, cubeSize
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	scale := 1.0 / float64(cubeSize-1)
	for b := range cubeSize {
		bv := to8(float64(b) * scale)
		for g := range cubeSize {
			gv := to8(float64(g) * scale)
			for r := range cubeSize {
				rv := to8(float64(r) * scale)
				img.SetRGBA(b*cubeSize+r, g, color.RGBA{R: rv, G: gv, B: bv, A: 255})
			}
		}
	}
	return img
}

// IdentityHaldLUT builds an identity Hald CLUT of size (level^3) x (level^3)
// (for example IdentityHaldLUT(4) returns a 64x64 image with N=16; IdentityHaldLUT(8) returns 512x512 with N=64;
// level is clamped to [2, 16]).
func IdentityHaldLUT(level int) *image.RGBA {
	if level < lutMinHaldLevel {
		level = lutMinHaldLevel
	} else if level > lutMaxHaldLevel {
		level = lutMaxHaldLevel
	}
	n := level * level
	side := level * level * level
	img := image.NewRGBA(image.Rect(0, 0, side, side))
	scale := 1.0 / float64(n-1)
	for b := range n {
		bv := to8(float64(b) * scale)
		for g := range n {
			gv := to8(float64(g) * scale)
			gSlice := g / level
			gCol := g % level
			y := b*level + gSlice
			xBase := gCol * n
			for r := range n {
				rv := to8(float64(r) * scale)
				img.SetRGBA(xBase+r, y, color.RGBA{R: rv, G: gv, B: bv, A: 255})
			}
		}
	}
	return img
}

// colorLUTSource is ColorLUTEffect's Kage program supporting both 2D horizontal strip LUTs
// (N*N x N) and Hald CLUTs (L^3 x L^3) with exact trilinear interpolation and Intensity blend.
const colorLUTSource = `package main

// Intensity blends between the original frame (0) and the LUT-graded color (1).
// Values <= 0 or NaN leave the frame unchanged; values > 1 clamp to 1.
var Intensity float

func lutTexel(r float, g float, b float, n float, haldLevel float) vec3 {
	tx := 0.0
	ty := 0.0
	if haldLevel > 0.5 {
		gSlice := floor((g + 0.5) / haldLevel)
		gCol := g - gSlice*haldLevel
		tx = gCol*n + r
		ty = b*haldLevel + gSlice
	} else {
		tx = b*n + r
		ty = g
	}
	t := Texture(vec2(tx+0.5, ty+0.5))
	if t.a > 0.00001 {
		return clamp(t.rgb/t.a, 0.0, 1.0)
	}
	return vec3(0.0)
}

func Effect(pos vec2) vec4 {
	c := Input(pos)
	intensity := Intensity
	if !(intensity > 0.0) || !(c.a > 0.0) {
		return c
	}
	if intensity > 1.0 {
		intensity = 1.0
	}
	size := TextureSize()
	if !(size.x >= 4.0 && size.y >= 2.0) {
		return c
	}
	n := 0.0
	haldLevel := 0.0
	if size.y >= 2.0 && size.y <= 64.0 && abs(size.x-size.y*size.y) < 0.5 {
		n = floor(size.y + 0.5)
	} else if abs(size.x-size.y) < 0.5 {
		for lv := 2; lv <= 16; lv++ {
			fl := float(lv)
			if abs(fl*fl*fl-size.x) < 0.5 {
				haldLevel = fl
				n = fl * fl
				break
			}
		}
	}
	if !(n >= 2.0) {
		return c
	}

	ca := clamp(c.a, 0.0, 1.0)
	rgb := clamp(c.rgb/c.a, 0.0, 1.0)
	maxIdx := n - 1.0
	rf := rgb.r * maxIdx
	gf := rgb.g * maxIdx
	bf := rgb.b * maxIdx

	r0 := floor(rf)
	g0 := floor(gf)
	b0 := floor(bf)
	r1 := min(r0+1.0, maxIdx)
	g1 := min(g0+1.0, maxIdx)
	b1 := min(b0+1.0, maxIdx)
	fr := rf - r0
	fg := gf - g0
	fb := bf - b0

	c000 := lutTexel(r0, g0, b0, n, haldLevel)
	c100 := lutTexel(r1, g0, b0, n, haldLevel)
	c010 := lutTexel(r0, g1, b0, n, haldLevel)
	c110 := lutTexel(r1, g1, b0, n, haldLevel)
	c001 := lutTexel(r0, g0, b1, n, haldLevel)
	c101 := lutTexel(r1, g0, b1, n, haldLevel)
	c011 := lutTexel(r0, g1, b1, n, haldLevel)
	c111 := lutTexel(r1, g1, b1, n, haldLevel)

	c00 := c000 + (c100-c000)*fr
	c10 := c010 + (c110-c010)*fr
	c01 := c001 + (c101-c001)*fr
	c11 := c011 + (c111-c011)*fr

	c0 := c00 + (c10-c00)*fg
	c1 := c01 + (c11-c01)*fg
	graded := clamp(c0+(c1-c0)*fb, 0.0, 1.0) * ca

	out := vec4(c.rgb+(graded-c.rgb)*intensity, ca)
	return vec4(clamp(out.rgb, vec3(0.0), vec3(ca)), ca)
}
`

// ColorLUTEffect returns a 3D color-grading LUT pass supporting both 2D horizontal strip LUTs
// (N*N x N such as 256x16 or 1024x32) and Hald CLUTs (L^3 x L^3 such as 64x64 or 512x512)
// with trilinear interpolation.
//
// Its uniform is Intensity in [0, 1] (0 or less, or NaN, leaves the frame unchanged).
// Passing a zero ImageSource or an image with unsupported LUT dimensions safely leaves the
// frame unchanged. Premultiplied alpha is preserved.
func ColorLUTEffect(lut core.ImageSource) Effect {
	return Effect{
		Name:      "color-lut",
		Source:    colorLUTSource,
		Reference: colorLUTReference,
		Texture:   lut,
	}
}

func colorLUTReference(in Input, u core.Uniforms, x, y float64) [4]float64 {
	c := in.At(x, y)
	intensity := Float(u, "Intensity")
	if !(intensity > 0) || !(c[3] > 0) {
		return c
	}
	if intensity > 1 {
		intensity = 1
	}
	tw, th := in.TextureSize()
	if !(tw >= 4 && th >= 2) {
		return c
	}
	var n, haldLevel float64
	if th >= lutMinStripSize && th <= lutMaxStripSize && math.Abs(tw-th*th) < 0.5 {
		n = math.Floor(th + 0.5)
	} else if math.Abs(tw-th) < 0.5 {
		for lv := lutMinHaldLevel; lv <= lutMaxHaldLevel; lv++ {
			fl := float64(lv)
			if math.Abs(fl*fl*fl-tw) < 0.5 {
				haldLevel = fl
				n = fl * fl
				break
			}
		}
	}
	if !(n >= 2) {
		return c
	}

	ca := clamp01(c[3])
	r := clamp01(c[0] / c[3])
	g := clamp01(c[1] / c[3])
	b := clamp01(c[2] / c[3])
	maxIdx := n - 1
	rf, gf, bf := r*maxIdx, g*maxIdx, b*maxIdx

	r0, g0, b0 := math.Floor(rf), math.Floor(gf), math.Floor(bf)
	r1, g1, b1 := math.Min(r0+1, maxIdx), math.Min(g0+1, maxIdx), math.Min(b0+1, maxIdx)
	fr, fg, fb := rf-r0, gf-g0, bf-b0

	texel := func(ri, gi, bi float64) [3]float64 {
		var tx, ty float64
		if haldLevel > 0.5 {
			gSlice := math.Floor((gi + 0.5) / haldLevel)
			gCol := gi - gSlice*haldLevel
			tx = gCol*n + ri
			ty = bi*haldLevel + gSlice
		} else {
			tx = bi*n + ri
			ty = gi
		}
		t := in.TextureAt(tx+0.5, ty+0.5)
		if t[3] > 0.00001 {
			return [3]float64{
				clamp01(t[0] / t[3]),
				clamp01(t[1] / t[3]),
				clamp01(t[2] / t[3]),
			}
		}
		return [3]float64{}
	}

	c000 := texel(r0, g0, b0)
	c100 := texel(r1, g0, b0)
	c010 := texel(r0, g1, b0)
	c110 := texel(r1, g1, b0)
	c001 := texel(r0, g0, b1)
	c101 := texel(r1, g0, b1)
	c011 := texel(r0, g1, b1)
	c111 := texel(r1, g1, b1)

	var out [4]float64
	out[3] = ca
	for ch := range 3 {
		c00 := c000[ch] + (c100[ch]-c000[ch])*fr
		c10 := c010[ch] + (c110[ch]-c010[ch])*fr
		c01 := c001[ch] + (c101[ch]-c001[ch])*fr
		c11 := c011[ch] + (c111[ch]-c011[ch])*fr
		v0 := c00 + (c10-c00)*fg
		v1 := c01 + (c11-c01)*fg
		graded := clamp01(v0+(v1-v0)*fb) * ca
		out[ch] = clampRange(c[ch]+(graded-c[ch])*intensity, 0, ca)
	}
	return out
}
