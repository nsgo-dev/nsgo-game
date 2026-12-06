package postfx

import (
	"math"

	"github.com/nsgo-dev/nsgo/core"
)

// chromaticAberrationSource is ChromaticAberrationEffect's Kage program. Its three radial channel taps match chromaticAberrationReference on the CPU.
const chromaticAberrationSource = `package main

// Amount is the radial channel offset as a fraction of the frame's half-diagonal at the corners; 0 or non-finite passes the input through unchanged.
var Amount float

// Center is the optical center in normalized frame coordinates from (0, 0) at the top-left to (1, 1) at the bottom-right; (0, 0) or non-finite defaults to (0.5, 0.5), the frame center.
var Center vec2

func Effect(pos vec2) vec4 {
	cg := Input(pos)
	amt := Amount
	size := InputSize()
	if !(abs(amt) < 1e30) || amt == 0 || !(size.x > 0 && size.y > 0) {
		return cg
	}
	cuv := Center
	if !(abs(cuv.x) < 1e6 && abs(cuv.y) < 1e6) || (cuv.x == 0 && cuv.y == 0) {
		cuv = vec2(0.5, 0.5)
	}
	center := cuv * size
	d := pos - center
	halfDiag := max(length(size)*0.5, 0.0001)
	r := length(d) / halfDiag
	shift := clamp(amt*r*r, -1e6, 1e6)
	cr := Input(pos + d*shift)
	cb := Input(pos - d*shift)
	a := clamp(cg.a, 0.0, 1.0)
	return vec4(clamp(cr.r, 0.0, a), clamp(cg.g, 0.0, a), clamp(cb.b, 0.0, a), a)
}
`

// ChromaticAberrationEffect returns an effect that offsets red and blue radially from the optical center while keeping green and alpha unshifted: red samples at center + d*(1 + Amount*r^2), green at pos, and blue at center + d*(1 - Amount*r^2), where d = pos - center and r is normalized to the frame's half-diagonal. Its uniforms are:
//
//   - Amount, the radial channel shift as a fraction of the half-diagonal at the corners; 0 or non-finite leaves the frame unchanged;
//   - Center, a vec2 optical center in normalized frame coordinates from (0, 0) to (1, 1); (0, 0) (when left out) or non-finite defaults to (0.5, 0.5), the frame center.
//
// Each uniform is a number or an AnimatedNode. The output keeps each pixel's alpha and clamps RGB to [0, alpha] so colors stay premultiplied.
//
// Like Bloom, ChromaticAberrationEffect reads its input 3 times per pixel and multiplies the taps of the passes before it in a fused chain, so put it first or after single-tap passes rather than after multi-tap passes such as Bloom. The effect has a Reference, so a chain of it draws a reference picture.
func ChromaticAberrationEffect() Effect {
	return Effect{Name: "chromatic-aberration", Source: chromaticAberrationSource, Reference: chromaticAberrationReference}
}

// chromaticAberrationReference is chromaticAberrationSource on the CPU.
func chromaticAberrationReference(in Input, u core.Uniforms, x, y float64) [4]float64 {
	cg := in.At(x, y)
	amt := Float(u, "Amount")
	w, h := in.Size()
	if !(math.Abs(amt) < 1e30) || amt == 0 || !(w > 0 && h > 0) {
		return cg
	}
	cv := vector(u, "Center", 2)
	cux, cuy := cv[0], cv[1]
	if !(math.Abs(cux) < 1e6 && math.Abs(cuy) < 1e6) || (cux == 0 && cuy == 0) {
		cux, cuy = 0.5, 0.5
	}
	cx, cy := cux*w, cuy*h
	dx, dy := x-cx, y-cy
	halfDiag := math.Max(math.Hypot(w, h)*0.5, 0.0001)
	r := math.Hypot(dx, dy) / halfDiag
	shift := clampRange(amt*r*r, -1e6, 1e6)
	cr := in.At(x+dx*shift, y+dy*shift)
	cb := in.At(x-dx*shift, y-dy*shift)
	a := saturate(cg[3])
	return [4]float64{
		clampRange(cr[0], 0, a),
		clampRange(cg[1], 0, a),
		clampRange(cb[2], 0, a),
		a,
	}
}

// clampRange clamps v to [lo, hi], returning lo when v is NaN.
func clampRange(v, lo, hi float64) float64 {
	if !(v > lo) {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
