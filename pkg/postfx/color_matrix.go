package postfx

import (
	"math"

	"github.com/nsgo-dev/nsgo/core"
)

// ColorMatrix is a row-major 4x5 straight-alpha RGBA color transform matching
// pkg/sprite.ColorMatrix: rows 0..3 compute output R, G, B, A from input (r, g, b, a, 1).
type ColorMatrix [20]float32

// IdentityColorMatrix returns the 4x5 matrix that leaves straight RGBA unchanged.
func IdentityColorMatrix() ColorMatrix {
	var m ColorMatrix
	m[0], m[6], m[12], m[18] = 1, 1, 1, 1
	return m
}

func finiteFloat32(v float32) float32 {
	f := float64(v)
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	return v
}

// Apply transforms the straight-alpha color (r, g, b, a) without clamping.
func (m ColorMatrix) Apply(r, g, b, a float32) (float32, float32, float32, float32) {
	v := [4]float32{r, g, b, a}
	var o [4]float32
	for i := range 4 {
		o[i] = m[i*5+4]
		for j := range 4 {
			o[i] += m[i*5+j] * v[j]
		}
	}
	return o[0], o[1], o[2], o[3]
}

// Mul composes two 4x5 color transforms so (m.Mul(other)).Apply(c) equals m.Apply(other.Apply(c)).
func (m ColorMatrix) Mul(other ColorMatrix) ColorMatrix {
	var out ColorMatrix
	for r := range 4 {
		for c := range 4 {
			var sum float32
			for k := range 4 {
				sum += m[r*5+k] * other[k*5+c]
			}
			out[r*5+c] = sum
		}
		off := m[r*5+4]
		for k := range 4 {
			off += m[r*5+k] * other[k*5+4]
		}
		out[r*5+4] = off
	}
	return out
}

// BrightnessColorMatrix returns a matrix that adds v to red, green, and blue (preserving alpha).
// Non-finite values act as 0.
func BrightnessColorMatrix(v float32) ColorMatrix {
	v = finiteFloat32(v)
	m := IdentityColorMatrix()
	m[4], m[9], m[14] = v, v, v
	return m
}

// ContrastColorMatrix returns a matrix that scales red, green, and blue around mid-gray (0.5) by factor.
// Factor 1 is identity, 0 collapses to mid-gray, >1 increases contrast. Negative or non-finite values default to 1.
func ContrastColorMatrix(factor float32) ColorMatrix {
	f := float64(factor)
	if math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
		return IdentityColorMatrix()
	}
	t := float32(0.5 * (1 - f))
	m := IdentityColorMatrix()
	m[0], m[6], m[12] = factor, factor, factor
	m[4], m[9], m[14] = t, t, t
	return m
}

// SaturationColorMatrix returns a matrix that interpolates between Rec. 709 grayscale (s = 0)
// and identity (s = 1); values > 1 boost saturation. Negative or non-finite values default to 1.
func SaturationColorMatrix(s float32) ColorMatrix {
	f := float64(s)
	if math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
		return IdentityColorMatrix()
	}
	const lr, lg, lb = 0.2126, 0.7152, 0.0722
	inv := 1 - f
	r := float32(inv * lr)
	g := float32(inv * lg)
	b := float32(inv * lb)
	return ColorMatrix{
		r + s, g, b, 0, 0,
		r, g + s, b, 0, 0,
		r, g, b + s, 0, 0,
		0, 0, 0, 1, 0,
	}
}

// HueRotateColorMatrix returns a matrix that rotates hue by rad radians while approximately
// preserving luminance, matching pkg/sprite.HueRotate. Non-finite values return identity.
func HueRotateColorMatrix(rad float32) ColorMatrix {
	f := float64(rad)
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return IdentityColorMatrix()
	}
	c, s := float32(math.Cos(f)), float32(math.Sin(f))
	return ColorMatrix{
		.213 + .787*c - .213*s, .715 - .715*c - .715*s, .072 - .072*c + .928*s, 0, 0,
		.213 - .213*c + .143*s, .715 + .285*c + .140*s, .072 - .072*c - .283*s, 0, 0,
		.213 - .213*c - .787*s, .715 - .715*c + .715*s, .072 + .928*c + .072*s, 0, 0,
		0, 0, 0, 1, 0,
	}
}

// GrayscaleColorMatrix returns a matrix that maps RGB to Rec. 709 luminance while keeping alpha,
// matching pkg/sprite.Grayscale.
func GrayscaleColorMatrix() ColorMatrix {
	m := ColorMatrix{}
	m[0], m[1], m[2] = .2126, .7152, .0722
	m[5], m[6], m[7] = m[0], m[1], m[2]
	m[10], m[11], m[12] = m[0], m[1], m[2]
	m[18] = 1
	return m
}

// SepiaColorMatrix returns a matrix that blends between identity (amount = 0) and warm sepia
// tone (amount = 1). Amount is clamped to [0, 1] with NaN acting as 0.
func SepiaColorMatrix(amount float32) ColorMatrix {
	k := float32(saturate(float64(amount)))
	inv := 1 - k
	return ColorMatrix{
		inv + 0.393*k, 0.769 * k, 0.189 * k, 0, 0,
		0.349 * k, inv + 0.686*k, 0.168 * k, 0, 0,
		0.272 * k, 0.534 * k, inv + 0.131*k, 0, 0,
		0, 0, 0, 1, 0,
	}
}

// InvertColorMatrix returns a matrix that inverts red, green, and blue while keeping alpha,
// matching pkg/sprite.Invert.
func InvertColorMatrix() ColorMatrix {
	m := IdentityColorMatrix()
	m[0], m[6], m[12] = -1, -1, -1
	m[4], m[9], m[14] = 1, 1, 1
	return m
}

// Uniforms packs m for ColorMatrixEffect with full blend (Amount = 1).
// Any non-finite matrix entries are sanitized to 0.
func (m ColorMatrix) Uniforms() core.Uniforms {
	return m.UniformsWithAmount(1)
}

// UniformsWithAmount packs m for ColorMatrixEffect blended with the input by amount in [0, 1].
func (m ColorMatrix) UniformsWithAmount(amount float32) core.Uniforms {
	buf := &[20]float32{
		finiteFloat32(m[0]), finiteFloat32(m[1]), finiteFloat32(m[2]), finiteFloat32(m[3]),
		finiteFloat32(m[5]), finiteFloat32(m[6]), finiteFloat32(m[7]), finiteFloat32(m[8]),
		finiteFloat32(m[10]), finiteFloat32(m[11]), finiteFloat32(m[12]), finiteFloat32(m[13]),
		finiteFloat32(m[15]), finiteFloat32(m[16]), finiteFloat32(m[17]), finiteFloat32(m[18]),
		finiteFloat32(m[4]), finiteFloat32(m[9]), finiteFloat32(m[14]), finiteFloat32(m[19]),
	}
	return core.Uniforms{
		"Row0":   buf[0:4:4],
		"Row1":   buf[4:8:8],
		"Row2":   buf[8:12:12],
		"Row3":   buf[12:16:16],
		"Offset": buf[16:20:20],
		"Amount": float32(saturate(float64(amount))),
	}
}

// colorMatrixSource is ColorMatrixEffect's Kage program. It unpremultiplies the input color,
// applies the 4x5 straight-alpha transform, clamps to [0, 1], re-premultiplies, and blends by Amount.
const colorMatrixSource = `package main

// Row0..Row3 are the four 4-component matrix rows for R, G, B, A.
var Row0 vec4
var Row1 vec4
var Row2 vec4
var Row3 vec4

// Offset holds the 5th column additive offsets for (R, G, B, A).
var Offset vec4

// Amount blends between the input (0) and the transformed color (1). 0 or less, or NaN, leaves the frame unchanged.
var Amount float

func finiteScalar(v float) float {
	if !(v > -1e30 && v < 1e30) {
		return 0.0
	}
	return v
}

func finiteVec4(v vec4) vec4 {
	return vec4(finiteScalar(v.x), finiteScalar(v.y), finiteScalar(v.z), finiteScalar(v.w))
}

func Effect(pos vec2) vec4 {
	c := Input(pos)
	amt := Amount
	if !(amt > 0.0) {
		return c
	}
	if amt > 1.0 {
		amt = 1.0
	}
	r0 := finiteVec4(Row0)
	r1 := finiteVec4(Row1)
	r2 := finiteVec4(Row2)
	r3 := finiteVec4(Row3)
	off := finiteVec4(Offset)

	a := clamp(c.a, 0.0, 1.0)
	rgb := vec3(0.0)
	if a > 0.00001 {
		rgb = clamp(c.rgb/a, 0.0, 1.0)
	}
	src := vec4(rgb, a)
	outR := clamp(dot(r0, src)+off.x, 0.0, 1.0)
	outG := clamp(dot(r1, src)+off.y, 0.0, 1.0)
	outB := clamp(dot(r2, src)+off.z, 0.0, 1.0)
	outA := clamp(dot(r3, src)+off.w, 0.0, 1.0)
	premul := vec4(outR*outA, outG*outA, outB*outA, outA)
	return c + (premul-c)*amt
}
`

// ColorMatrixEffect returns a single-tap 4x5 RGBA color-grading effect.
// Pass ColorMatrix.Uniforms() or ColorMatrix.UniformsWithAmount(amount) as its uniforms.
// Omitting uniforms (Amount == 0) passes the input through unchanged. Premultiplied alpha
// is unpremultiplied before applying the straight-alpha matrix and re-premultiplied afterward.
func ColorMatrixEffect() Effect {
	return Effect{
		Name:      "color-matrix",
		Source:    colorMatrixSource,
		Reference: colorMatrixReference,
	}
}

func finite64(v float64) float64 {
	if !(v > -1e30 && v < 1e30) {
		return 0
	}
	return v
}

func finiteVec4CPU(v [4]float64) [4]float64 {
	return [4]float64{finite64(v[0]), finite64(v[1]), finite64(v[2]), finite64(v[3])}
}

func colorMatrixReference(in Input, u core.Uniforms, x, y float64) [4]float64 {
	c := in.At(x, y)
	amt := Float(u, "Amount")
	if !(amt > 0) {
		return c
	}
	if amt > 1 {
		amt = 1
	}
	r0 := finiteVec4CPU(vector(u, "Row0", 4))
	r1 := finiteVec4CPU(vector(u, "Row1", 4))
	r2 := finiteVec4CPU(vector(u, "Row2", 4))
	r3 := finiteVec4CPU(vector(u, "Row3", 4))
	off := finiteVec4CPU(vector(u, "Offset", 4))

	a := clamp01(c[3])
	var r, g, b float64
	if a > 0.00001 {
		r = clamp01(c[0] / a)
		g = clamp01(c[1] / a)
		b = clamp01(c[2] / a)
	}
	dot4 := func(row [4]float64) float64 {
		return row[0]*r + row[1]*g + row[2]*b + row[3]*a
	}
	outR := clamp01(dot4(r0) + off[0])
	outG := clamp01(dot4(r1) + off[1])
	outB := clamp01(dot4(r2) + off[2])
	outA := clamp01(dot4(r3) + off[3])
	premul := [4]float64{outR * outA, outG * outA, outB * outA, outA}
	for ch := range 4 {
		c[ch] += (premul[ch] - c[ch]) * amt
	}
	return c
}
