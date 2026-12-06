package postfx

import (
	"math"

	"github.com/nsgo-dev/nsgo/core"
)

// filmGrainSource is FilmGrainEffect's Kage program. Its integer-only float32 hash matches filmGrainReference on the CPU bit for bit.
const filmGrainSource = `package main

// Strength scales the zero-mean luminance noise added to unpremultiplied RGB, from 0 (no grain) to 1; values outside 0 to 1 are clamped, and NaN acts as 0.
var Strength float

// Size is the grain cell size in frame pixels; 0 or less, or non-finite, defaults to 1.
var Size float

// Seed selects the deterministic noise pattern.
var Seed float

// Frame advances the deterministic noise pattern per frame.
var Frame float

// grainMix is a bijective permutation on integers in [0, 4095] built from floor, power-of-2 mod and integer arithmetic kept strictly below 2^24 so float32 GPU shaders and the CPU Reference agree exactly.
func grainMix(h float) float {
	h = mod(h*1669.0+1013.0, 4096.0)
	hi := floor(h / 64.0)
	lo := h - hi*64.0
	nlo := mod(hi+lo*lo*7.0+lo*19.0+11.0, 64.0)
	h = lo*64.0 + nlo
	h = mod(h*2893.0+1361.0, 4096.0)
	hi = floor(h / 64.0)
	lo = h - hi*64.0
	nlo = mod(hi+lo*lo*13.0+lo*29.0+23.0, 64.0)
	return lo*64.0 + nlo
}

func Effect(pos vec2) vec4 {
	c := Input(pos)
	s := Strength
	if !(s > 0) {
		return c
	}
	if s > 1.0 {
		s = 1.0
	}
	if !(c.a > 0) {
		return c
	}
	cell := Size
	if !(cell > 0 && cell < 1e30) {
		cell = 1.0
	}
	if cell < 0.001 {
		cell = 0.001
	}
	seed := Seed
	if !(abs(seed) < 16777216.0) {
		seed = 0.0
	}
	frame := Frame
	if !(abs(frame) < 16777216.0) {
		frame = 0.0
	}
	qx := floor(pos.x / cell)
	if !(abs(qx) < 16777216.0) {
		qx = 0.0
	}
	qy := floor(pos.y / cell)
	if !(abs(qy) < 16777216.0) {
		qy = 0.0
	}
	cx := mod(qx, 4096.0)
	cy := mod(qy, 4096.0)
	s0 := mod(floor(seed), 4096.0)
	s1 := mod(floor(seed/4096.0), 4096.0)
	f0 := mod(floor(frame), 4096.0)
	f1 := mod(floor(frame/4096.0), 4096.0)
	h := grainMix(cx)
	h = grainMix(mod(h+cy, 4096.0))
	h = grainMix(mod(h+s0, 4096.0))
	h = grainMix(mod(h+f0, 4096.0))
	if s1 != 0.0 || f1 != 0.0 {
		h = grainMix(mod(h+s1, 4096.0))
		h = grainMix(mod(h+f1, 4096.0))
	}
	n := (h+0.5)/2048.0 - 1.0
	a := clamp(c.a, 0.0, 1.0)
	rgb := clamp(c.rgb/c.a, 0.0, 1.0)
	out := clamp(rgb+vec3(n*s), 0.0, 1.0)
	return vec4(out*a, a)
}
`

// FilmGrainEffect returns an effect that adds deterministic, zero-mean luminance noise to unpremultiplied RGB and re-premultiplies while keeping each pixel's alpha. Its uniforms are:
//
//   - Strength, the noise amplitude in [0, 1]; 0 or less, or NaN, passes the input through unchanged, and values above 1 act as 1;
//   - Size, the grain cell size in frame pixels; 0 or less, or non-finite, defaults to 1;
//   - Seed, a deterministic pattern seed;
//   - Frame, a deterministic frame index so a rendered sequence gets moving, reproducible grain.
//
// Each uniform is a number or an AnimatedNode. The hash uses exact float32 integer arithmetic below 2^24 with floor and power-of-2 mod rather than fract(sin(x)), so the GPU shader and CPU Reference agree identically for the same Seed and Frame. Each output pixel reads its input once. The effect has a Reference, so a chain of it draws a reference picture.
func FilmGrainEffect() Effect {
	return Effect{Name: "film-grain", Source: filmGrainSource, Reference: filmGrainReference}
}

// floorMod matches GLSL/Kage mod(x, m) = x - m*floor(x/m) for positive m.
func floorMod(x, m float64) float64 {
	return x - m*math.Floor(x/m)
}

// grainMixCPU mirrors grainMix in filmGrainSource with exact integer arithmetic in [0, 4095].
func grainMixCPU(h float64) float64 {
	h = floorMod(h*1669+1013, 4096)
	hi := math.Floor(h / 64)
	lo := h - hi*64
	nlo := floorMod(hi+lo*lo*7+lo*19+11, 64)
	h = lo*64 + nlo
	h = floorMod(h*2893+1361, 4096)
	hi = math.Floor(h / 64)
	lo = h - hi*64
	nlo = floorMod(hi+lo*lo*13+lo*29+23, 64)
	return lo*64 + nlo
}

// filmGrainReference is filmGrainSource on the CPU.
func filmGrainReference(in Input, u core.Uniforms, x, y float64) [4]float64 {
	c := in.At(x, y)
	s := Float(u, "Strength")
	if !(s > 0) {
		return c
	}
	if s > 1 {
		s = 1
	}
	if !(c[3] > 0) {
		return c
	}
	cell := float64(float32(Float(u, "Size")))
	if !(cell > 0 && cell < 1e30) {
		cell = 1
	}
	if cell < 0.001 {
		cell = 0.001
	}
	seed := float64(float32(Float(u, "Seed")))
	if !(math.Abs(seed) < 16777216) {
		seed = 0
	}
	frame := float64(float32(Float(u, "Frame")))
	if !(math.Abs(frame) < 16777216) {
		frame = 0
	}
	qx := math.Floor(float64(float32(x) / float32(cell)))
	if !(math.Abs(qx) < 16777216) {
		qx = 0
	}
	qy := math.Floor(float64(float32(y) / float32(cell)))
	if !(math.Abs(qy) < 16777216) {
		qy = 0
	}
	cx := floorMod(qx, 4096)
	cy := floorMod(qy, 4096)
	s0 := floorMod(math.Floor(seed), 4096)
	s1 := floorMod(math.Floor(seed/4096), 4096)
	f0 := floorMod(math.Floor(frame), 4096)
	f1 := floorMod(math.Floor(frame/4096), 4096)
	h := grainMixCPU(cx)
	h = grainMixCPU(floorMod(h+cy, 4096))
	h = grainMixCPU(floorMod(h+s0, 4096))
	h = grainMixCPU(floorMod(h+f0, 4096))
	if s1 != 0 || f1 != 0 {
		h = grainMixCPU(floorMod(h+s1, 4096))
		h = grainMixCPU(floorMod(h+f1, 4096))
	}
	n := (h+0.5)/2048 - 1
	a := saturate(c[3])
	var out [4]float64
	out[3] = a
	delta := n * s
	for i := range 3 {
		rgb := saturate(c[i] / c[3])
		out[i] = saturate(rgb+delta) * a
	}
	return out
}
