package postfx

import (
	"math"

	"github.com/nsgo-dev/nsgo/core"
)

// lensDistortionSource is LensDistortionEffect's program.
const lensDistortionSource = `package main

// K1 and K2 are the radial distortion coefficients. Positive values pull the
// sampled image toward the frame edges, while negative values push it inward.
var K1 float
var K2 float

// Scale zooms the sampled image so the transparent outside of a distorted
// frame can be hidden. Its default is 1.
var Scale float

func Effect(pos vec2) vec4 {
	size := InputSize()
	center := size * 0.5
	p := pos - center
	r := length(p) / max(length(size)*0.5, 0.0001)
	r2 := r * r
	scale := Scale
	if scale <= 0.0 {
		scale = 1.0
	}
	factor := (1.0 + K1*r2 + K2*r2*r2) / scale
	return Input(center + p*factor)
}
`

// LensDistortionEffect returns a radial Brown-Conrady lens pass. K1 and K2
// control the quadratic and quartic radial terms, and Scale zooms the sampled
// image. The default uniforms are K1 = 0, K2 = 0 and Scale = 1. Positive
// coefficients pull samples toward the frame edges. The effect has a CPU
// Reference, so it can be used in deterministic headless rendering.
func LensDistortionEffect() Effect {
	return Effect{Name: "lens-distortion", Source: lensDistortionSource, Reference: lensDistortionReference}
}

// lensDistortionReference is lensDistortionSource on the CPU.
func lensDistortionReference(in Input, u core.Uniforms, x, y float64) [4]float64 {
	w, h := in.Size()
	cx, cy := w*0.5, h*0.5
	dx, dy := x-cx, y-cy
	r := math.Hypot(dx, dy) / math.Max(math.Hypot(w, h)*0.5, 0.0001)
	r2 := r * r
	scale := Float(u, "Scale")
	if math.IsNaN(scale) || math.IsInf(scale, 0) || scale <= 0 {
		scale = 1
	}
	factor := (1 + Float(u, "K1")*r2 + Float(u, "K2")*r2*r2) / scale
	return in.At(cx+dx*factor, cy+dy*factor)
}
