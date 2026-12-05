package postfx

import (
	"math"

	"github.com/nsgo-dev/nsgo/core"
)

// lensDistortionSource is LensDistortionEffect's Kage program. lensDistortionReference draws it on the CPU with the same handling of NaN, infinite and out-of-range uniforms.
const lensDistortionSource = `package main

// K1 and K2 are the quadratic and quartic radial coefficients: positive values give barrel distortion, negative values pincushion. NaN acts as 0, and values outside -16 to 16 are clamped.
var K1 float
var K2 float

// Scale zooms the sampled image: above 1 zooms in, below 1 zooms out. 0 or less, or NaN, acts as 1, and values outside 1/16 to 16 are clamped.
var Scale float

func Effect(pos vec2) vec4 {
	k1 := 0.0
	if K1 >= -16.0 {
		k1 = min(K1, 16.0)
	} else if K1 < -16.0 {
		k1 = -16.0
	}
	k2 := 0.0
	if K2 >= -16.0 {
		k2 = min(K2, 16.0)
	} else if K2 < -16.0 {
		k2 = -16.0
	}
	scale := Scale
	if !(scale > 0.0) {
		scale = 1.0
	}
	if scale < 0.0625 {
		scale = 0.0625
	}
	if scale > 16.0 {
		scale = 16.0
	}
	size := InputSize()
	center := size * 0.5
	p := pos - center
	r := length(p) / max(length(size)*0.5, 0.0001)
	r2 := r * r
	factor := (1.0 + k1*r2 + k2*r2*r2) / scale
	return Input(center + p*factor)
}
`

// LensDistortionEffect returns a radial Brown-Conrady lens pass around the frame center, with the radius measured in half-diagonals of the frame.
//
// Its uniforms, by name:
//
//   - K1 and K2: the quadratic and quartic radial coefficients, 0 by default. Positive values give barrel distortion, pulling samples from farther out so the image bulges; negative values give pincushion distortion. NaN acts as 0, and values outside -16 to 16 are clamped.
//   - Scale: zooms the sampled image, 1 by default. Above 1 zooms in, which hides the transparent corners barrel distortion leaves; below 1 zooms out. 0 or less, or NaN, acts as 1, and values outside 1/16 to 16 are clamped.
//
// Samples outside the input frame are transparent. The effect has a Reference, so a chain of it draws a reference picture headless.
func LensDistortionEffect() Effect {
	return Effect{Name: "lens-distortion", Source: lensDistortionSource, Reference: lensDistortionReference}
}

const (
	lensMaxCoefficient = 16
	lensMinScale       = 1.0 / 16
	lensMaxScale       = 16
)

// lensCoefficient bounds a radial coefficient as lensDistortionSource does: NaN acts as 0, and values outside -16 to 16 are clamped.
func lensCoefficient(k float64) float64 {
	if k >= -lensMaxCoefficient {
		return math.Min(k, lensMaxCoefficient)
	}
	if k < -lensMaxCoefficient {
		return -lensMaxCoefficient
	}
	return 0
}

// lensDistortionReference draws lensDistortionSource on the CPU.
func lensDistortionReference(in Input, u core.Uniforms, x, y float64) [4]float64 {
	k1 := lensCoefficient(Float(u, "K1"))
	k2 := lensCoefficient(Float(u, "K2"))
	scale := Float(u, "Scale")
	if !(scale > 0) {
		scale = 1
	}
	scale = math.Min(math.Max(scale, lensMinScale), lensMaxScale)
	w, h := in.Size()
	cx, cy := w*0.5, h*0.5
	dx, dy := x-cx, y-cy
	r := math.Hypot(dx, dy) / math.Max(math.Hypot(w, h)*0.5, 0.0001)
	r2 := r * r
	factor := (1 + k1*r2 + k2*r2*r2) / scale
	return in.At(cx+dx*factor, cy+dy*factor)
}
