package postfx

import (
	"math"

	"github.com/nsgo-dev/nsgo/core"
)

const (
	blurMaxRadius = 64.0
	blurMaxPasses = 8
	blurTapHalf   = 6
)

// BlurMode selects the multi-pass blur algorithm used by BlurPasses and NewBlurPipeline.
type BlurMode uint8

const (
	// BlurGaussian runs separable 1D horizontal and vertical Gaussian passes across pass barriers (O(2N) taps per pixel).
	BlurGaussian BlurMode = iota
	// BlurKawase runs Dual-Kawase downsample and upsample pyramid passes across pass barriers for wide, smooth blurs.
	BlurKawase
)

// BlurConfig configures a multi-pass separable Gaussian or Dual-Kawase blur.
type BlurConfig struct {
	// Mode selects BlurGaussian (default) or BlurKawase.
	Mode BlurMode
	// Radius is the blur reach in pixels. Values <= 0, NaN, or Inf clamp to 0 (identity).
	Radius float32
	// Passes is the iteration count (horizontal+vertical pairs for BlurGaussian, pyramid levels for BlurKawase). Values <= 0 default to 1; capped at 8.
	Passes int
	// ResolutionScale optionally downscales Gaussian passes in (0, 1]. Ignored for Kawase, which computes its own mip pyramid scales. Invalid values default to 1.
	ResolutionScale float32
}

// gaussianBlurSource is BlurEffect's 1D separable Gaussian Kage program (13 taps along Direction).
const gaussianBlurSource = `package main

// Radius is the blur reach in pixels; 0 or less, NaN, or Inf passes the input through unchanged. Clamped to 64.
var Radius float

// Direction is the 1D blur axis (for example (1, 0) horizontal or (0, 1) vertical). Zero or non-finite defaults to (1, 0).
var Direction vec2

func Effect(pos vec2) vec4 {
	c := Input(pos)
	r := Radius
	if !(r > 0.0) || !(r < 1e30) {
		return c
	}
	if r > 64.0 {
		r = 64.0
	}
	size := InputSize()
	if !(size.x > 0.0 && size.y > 0.0) {
		return c
	}
	dx := Direction.x
	dy := Direction.y
	if !(abs(dx) < 1e30 && abs(dy) < 1e30) || (dx == 0.0 && dy == 0.0) {
		dx = 1.0
		dy = 0.0
	}
	maxD := max(abs(dx), abs(dy))
	if !(maxD > 0.00001) {
		dx = 1.0
		dy = 0.0
	} else {
		dx /= maxD
		dy /= maxD
		dLen := sqrt(dx*dx + dy*dy)
		dx /= dLen
		dy /= dLen
	}
	step := 1.0
	if r > 6.0 {
		step = r / 6.0
	}
	sigma := max(r*0.5, 0.25)
	invTwoSigma2 := 0.5 / (sigma * sigma)
	lo := vec2(0.5, 0.5)
	hi := max(size-vec2(0.5, 0.5), lo)
	acc := vec4(0.0)
	weightSum := 0.0
	for i := 0; i < 13; i++ {
		k := float(i) - 6.0
		d := k * step
		w := exp(-d * d * invTwoSigma2)
		sp := clamp(pos+vec2(dx*d, dy*d), lo, hi)
		acc += Input(sp) * w
		weightSum += w
	}
	if !(weightSum > 0.0) {
		return c
	}
	out := acc / weightSum
	alpha := clamp(out.a, 0.0, 1.0)
	return vec4(clamp(out.rgb, vec3(0.0), vec3(alpha)), alpha)
}
`

// kawaseDownSource is KawaseDownEffect's symmetric 16-tap [1,3,3,1]x[1,3,3,1]/64 Dual-Kawase downsample Kage program. During a 2x downsample pos sits on the corner of four input pixels (pos = 2*px + 1.0), so the inner taps at ±0.5 read pixel centers, and the outer taps read the pixel centers nearest ±(Offset+0.5), at ±(floor(Offset+0.5)+0.5). Without that rounding a whole-number Offset+0.5 (Offset 0.5 or 1.5, which NewBlurPipeline and NewBloomPipeline produce) puts every outer tap on a pixel edge, where a nearest read takes either neighbour depending on the GPU's float rounding and the kernel reaches a pixel farther on one side than on the other.
const kawaseDownSource = `package main

// Offset is the outer tap distance in input pixels: the outer taps read the pixel centers nearest Offset + 0.5 away. 0 or less, NaN, or Inf passes the input through unchanged. Clamped to 64.
var Offset float

func Effect(pos vec2) vec4 {
	c := Input(pos)
	off := Offset
	if !(off > 0.0) || !(off < 1e30) {
		return c
	}
	if off > 64.0 {
		off = 64.0
	}
	size := InputSize()
	if !(size.x > 0.0 && size.y > 0.0) {
		return c
	}
	lo := vec2(0.5, 0.5)
	hi := max(size-vec2(0.5, 0.5), lo)
	b := floor(off+0.5) + 0.5
	inner := Input(clamp(pos+vec2(-0.5, -0.5), lo, hi))
	inner += Input(clamp(pos+vec2(0.5, -0.5), lo, hi))
	inner += Input(clamp(pos+vec2(-0.5, 0.5), lo, hi))
	inner += Input(clamp(pos+vec2(0.5, 0.5), lo, hi))

	side := Input(clamp(pos+vec2(-b, -0.5), lo, hi))
	side += Input(clamp(pos+vec2(b, -0.5), lo, hi))
	side += Input(clamp(pos+vec2(-b, 0.5), lo, hi))
	side += Input(clamp(pos+vec2(b, 0.5), lo, hi))
	side += Input(clamp(pos+vec2(-0.5, -b), lo, hi))
	side += Input(clamp(pos+vec2(0.5, -b), lo, hi))
	side += Input(clamp(pos+vec2(-0.5, b), lo, hi))
	side += Input(clamp(pos+vec2(0.5, b), lo, hi))

	corner := Input(clamp(pos+vec2(-b, -b), lo, hi))
	corner += Input(clamp(pos+vec2(b, -b), lo, hi))
	corner += Input(clamp(pos+vec2(-b, b), lo, hi))
	corner += Input(clamp(pos+vec2(b, b), lo, hi))

	out := (inner*9.0 + side*3.0 + corner) * 0.015625
	alpha := clamp(out.a, 0.0, 1.0)
	return vec4(clamp(out.rgb, vec3(0.0), vec3(alpha)), alpha)
}
`

// kawaseUpSource is KawaseUpEffect's 9-tap [1,2,1]x[1,2,1]/16 tent-filter upsample Kage program.
const kawaseUpSource = `package main

// Offset is the tent-filter tap distance in input pixels; 0 or less, NaN, or Inf passes the input through unchanged. Clamped to 64.
var Offset float

func Effect(pos vec2) vec4 {
	c := Input(pos)
	off := Offset
	if !(off > 0.0) || !(off < 1e30) {
		return c
	}
	if off > 64.0 {
		off = 64.0
	}
	size := InputSize()
	if !(size.x > 0.0 && size.y > 0.0) {
		return c
	}
	lo := vec2(0.5, 0.5)
	hi := max(size-vec2(0.5, 0.5), lo)
	sum := Input(clamp(pos, lo, hi)) * 4.0
	sum += Input(clamp(pos+vec2(-off, 0.0), lo, hi)) * 2.0
	sum += Input(clamp(pos+vec2(off, 0.0), lo, hi)) * 2.0
	sum += Input(clamp(pos+vec2(0.0, -off), lo, hi)) * 2.0
	sum += Input(clamp(pos+vec2(0.0, off), lo, hi)) * 2.0
	sum += Input(clamp(pos+vec2(-off, -off), lo, hi))
	sum += Input(clamp(pos+vec2(off, -off), lo, hi))
	sum += Input(clamp(pos+vec2(-off, off), lo, hi))
	sum += Input(clamp(pos+vec2(off, off), lo, hi))
	out := sum * 0.0625
	alpha := clamp(out.a, 0.0, 1.0)
	return vec4(clamp(out.rgb, vec3(0.0), vec3(alpha)), alpha)
}
`

// BlurEffect returns a 1D separable Gaussian blur effect with uniforms:
//
//   - Radius: blur reach in pixels (0 or less, NaN, or Inf passes through unchanged; clamped to 64).
//   - Direction: vec2 axis such as [1, 0] (horizontal, default when zero/non-finite) or [0, 1] (vertical).
//
// Pair a horizontal pass with a vertical pass carrying Barrier: true (or use BlurPasses / NewBlurPipeline)
// so large blurs evaluate 2N taps across an intermediate target instead of N^2 fused taps.
func BlurEffect() Effect {
	return Effect{
		Name:      "blur",
		Source:    gaussianBlurSource,
		Reference: gaussianBlurReference,
	}
}

// KawaseDownEffect returns a symmetric Dual-Kawase downsample blur effect with uniform Offset (clamped to [0, 64]).
func KawaseDownEffect() Effect {
	return Effect{
		Name:      "kawase-down",
		Source:    kawaseDownSource,
		Reference: kawaseDownReference,
	}
}

// KawaseUpEffect returns a 9-tap Dual-Kawase upsample tent-filter blur effect with uniform Offset (clamped to [0, 64]).
func KawaseUpEffect() Effect {
	return Effect{
		Name:      "kawase-up",
		Source:    kawaseUpSource,
		Reference: kawaseUpReference,
	}
}

func sanitizeBlurRadius(r float32) float32 {
	if !(r > 0) || math.IsInf(float64(r), 0) {
		return 0
	}
	if r > blurMaxRadius {
		return blurMaxRadius
	}
	return r
}

func sanitizeBlurPasses(n int) int {
	if n <= 0 {
		return 1
	}
	if n > blurMaxPasses {
		return blurMaxPasses
	}
	return n
}

// BlurPasses constructs the multi-pass effects (separated by Barrier: true) and matching
// per-effect uniforms for cfg. Pass the returned effects to Compile or CompilePipeline.
func BlurPasses(cfg BlurConfig) ([]Effect, []core.Uniforms) {
	radius := sanitizeBlurRadius(cfg.Radius)
	passes := sanitizeBlurPasses(cfg.Passes)

	if cfg.Mode == BlurKawase {
		effects := make([]Effect, 0, passes*2)
		uniforms := make([]core.Uniforms, 0, passes*2)
		offset := float32(0)
		if radius > 0 {
			offset = radius / float32(passes)
			if offset < 0.5 {
				offset = 0.5
			}
			if offset > blurMaxRadius {
				offset = blurMaxRadius
			}
		}
		// Downsample pyramid (keep scale = 1 when radius == 0 so radius 0 is exact identity).
		for i := range passes {
			scale := float32(1)
			if radius > 0 {
				scale = float32(math.Pow(0.5, float64(i+1)))
				if scale < 1.0/64.0 {
					scale = 1.0 / 64.0
				}
			}
			eff := KawaseDownEffect()
			eff.Barrier = i > 0
			eff.ResolutionScale = scale
			eff.MaxSampleOffset = float64(offset)
			effects = append(effects, eff)
			uniforms = append(uniforms, core.Uniforms{"Offset": offset})
		}
		// Upsample pyramid back to full resolution.
		for i := passes - 1; i >= 0; i-- {
			scale := float32(1)
			if radius > 0 && i > 0 {
				scale = float32(math.Pow(0.5, float64(i)))
				if scale < 1.0/64.0 {
					scale = 1.0 / 64.0
				}
			}
			eff := KawaseUpEffect()
			eff.Barrier = true
			eff.ResolutionScale = scale
			eff.MaxSampleOffset = float64(offset)
			effects = append(effects, eff)
			uniforms = append(uniforms, core.Uniforms{"Offset": offset})
		}
		return effects, uniforms
	}

	// Default: separable Gaussian horizontal + vertical pairs separated by pass barriers.
	// Pass 0's horizontal blur reads full-resolution input (Radius = radius), while pass 0's
	// vertical blur and all subsequent passes read the scale-resolution intermediate
	// (Radius = radius * scale) so horizontal and vertical blur reach stay isotropic.
	scale := sanitizeResolutionScale(cfg.ResolutionScale)
	if radius == 0 {
		scale = 1
	}
	scaledRadius := radius * scale
	effects := make([]Effect, 0, passes*2)
	uniforms := make([]core.Uniforms, 0, passes*2)
	for i := range passes {
		hRadius := scaledRadius
		if i == 0 {
			hRadius = radius
		}
		vRadius := scaledRadius

		h := BlurEffect()
		h.Name = "blur-h"
		h.Barrier = i > 0
		h.ResolutionScale = scale
		h.MaxSampleOffset = float64(hRadius)

		v := BlurEffect()
		v.Name = "blur-v"
		v.Barrier = true
		v.ResolutionScale = scale
		v.MaxSampleOffset = float64(vRadius)

		effects = append(effects, h, v)
		uniforms = append(uniforms,
			core.Uniforms{"Radius": hRadius, "Direction": []float32{1, 0}},
			core.Uniforms{"Radius": vRadius, "Direction": []float32{0, 1}},
		)
	}
	return effects, uniforms
}

// NewBlurPipeline compiles BlurPasses(cfg) into a ready-to-draw multi-pass Pipeline
// and returns the pipeline together with its default per-effect uniforms.
func NewBlurPipeline(cfg BlurConfig) (*Pipeline, []core.Uniforms, error) {
	effects, uniforms := BlurPasses(cfg)
	p, err := CompilePipeline(effects...)
	if err != nil {
		return nil, nil, err
	}
	return p, uniforms, nil
}

func gaussianBlurReference(in Input, u core.Uniforms, x, y float64) [4]float64 {
	c := in.At(x, y)
	r := Float(u, "Radius")
	if !(r > 0) || !(r < 1e30) {
		return c
	}
	if r > blurMaxRadius {
		r = blurMaxRadius
	}
	w, h := in.Size()
	if !(w > 0 && h > 0) {
		return c
	}
	dir := vector(u, "Direction", 2)
	dx, dy := dir[0], dir[1]
	if !(math.Abs(dx) < 1e30 && math.Abs(dy) < 1e30) || (dx == 0 && dy == 0) {
		dx, dy = 1, 0
	}
	maxD := math.Max(math.Abs(dx), math.Abs(dy))
	if !(maxD > 0.00001) {
		dx, dy = 1, 0
	} else {
		dx /= maxD
		dy /= maxD
		dLen := math.Sqrt(dx*dx + dy*dy)
		dx /= dLen
		dy /= dLen
	}
	step := 1.0
	if r > float64(blurTapHalf) {
		step = r / float64(blurTapHalf)
	}
	sigma := math.Max(r*0.5, 0.25)
	invTwoSigma2 := 0.5 / (sigma * sigma)
	maxX, maxY := math.Max(w-0.5, 0.5), math.Max(h-0.5, 0.5)
	var acc [4]float64
	weightSum := 0.0
	for i := range blurTapHalf*2 + 1 {
		d := float64(i-blurTapHalf) * step
		wt := math.Exp(-d * d * invTwoSigma2)
		sx := clampRange(x+dx*d, 0.5, maxX)
		sy := clampRange(y+dy*d, 0.5, maxY)
		s := in.At(sx, sy)
		for ch := range 4 {
			acc[ch] += s[ch] * wt
		}
		weightSum += wt
	}
	if !(weightSum > 0) {
		return c
	}
	invW := 1.0 / weightSum
	alpha := clamp01(acc[3] * invW)
	return [4]float64{
		clampRange(acc[0]*invW, 0, alpha),
		clampRange(acc[1]*invW, 0, alpha),
		clampRange(acc[2]*invW, 0, alpha),
		alpha,
	}
}

func kawaseDownReference(in Input, u core.Uniforms, x, y float64) [4]float64 {
	c := in.At(x, y)
	off := Float(u, "Offset")
	if !(off > 0) || !(off < 1e30) {
		return c
	}
	if off > blurMaxRadius {
		off = blurMaxRadius
	}
	w, h := in.Size()
	if !(w > 0 && h > 0) {
		return c
	}
	maxX, maxY := math.Max(w-0.5, 0.5), math.Max(h-0.5, 0.5)
	at := func(px, py float64) [4]float64 {
		return in.At(clampRange(px, 0.5, maxX), clampRange(py, 0.5, maxY))
	}
	b := math.Floor(off+0.5) + 0.5
	inners := [4][4]float64{
		at(x-0.5, y-0.5), at(x+0.5, y-0.5), at(x-0.5, y+0.5), at(x+0.5, y+0.5),
	}
	sides := [8][4]float64{
		at(x-b, y-0.5), at(x+b, y-0.5), at(x-b, y+0.5), at(x+b, y+0.5),
		at(x-0.5, y-b), at(x+0.5, y-b), at(x-0.5, y+b), at(x+0.5, y+b),
	}
	corners := [4][4]float64{
		at(x-b, y-b), at(x+b, y-b), at(x-b, y+b), at(x+b, y+b),
	}
	var out [4]float64
	for ch := range 4 {
		var sIn, sSide, sCorner float64
		for i := range 4 {
			sIn += inners[i][ch]
			sCorner += corners[i][ch]
		}
		for i := range 8 {
			sSide += sides[i][ch]
		}
		out[ch] = (sIn*9 + sSide*3 + sCorner) * 0.015625
	}
	alpha := clamp01(out[3])
	return [4]float64{
		clampRange(out[0], 0, alpha),
		clampRange(out[1], 0, alpha),
		clampRange(out[2], 0, alpha),
		alpha,
	}
}

func kawaseUpReference(in Input, u core.Uniforms, x, y float64) [4]float64 {
	c := in.At(x, y)
	off := Float(u, "Offset")
	if !(off > 0) || !(off < 1e30) {
		return c
	}
	if off > blurMaxRadius {
		off = blurMaxRadius
	}
	w, h := in.Size()
	if !(w > 0 && h > 0) {
		return c
	}
	maxX, maxY := math.Max(w-0.5, 0.5), math.Max(h-0.5, 0.5)
	at := func(px, py float64) [4]float64 {
		return in.At(clampRange(px, 0.5, maxX), clampRange(py, 0.5, maxY))
	}
	c0 := at(x, y)
	a0 := at(x-off, y)
	a1 := at(x+off, y)
	a2 := at(x, y-off)
	a3 := at(x, y+off)
	d0 := at(x-off, y-off)
	d1 := at(x+off, y-off)
	d2 := at(x-off, y+off)
	d3 := at(x+off, y+off)
	var out [4]float64
	for ch := range 4 {
		out[ch] = (c0[ch]*4 + (a0[ch]+a1[ch]+a2[ch]+a3[ch])*2 + d0[ch] + d1[ch] + d2[ch] + d3[ch]) * 0.0625
	}
	alpha := clamp01(out[3])
	return [4]float64{
		clampRange(out[0], 0, alpha),
		clampRange(out[1], 0, alpha),
		clampRange(out[2], 0, alpha),
		alpha,
	}
}
