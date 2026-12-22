package sprite

import (
	"math"
	"sync"

	"github.com/nsgo-dev/nsgo/core"
)

// ColorMatrix is a row-major 4x5 straight-alpha color transform.
type ColorMatrix [20]float32

// IdentityColorMatrix returns the matrix that leaves colors unchanged.
func IdentityColorMatrix() ColorMatrix {
	m := ColorMatrix{}
	m[0], m[6], m[12], m[18] = 1, 1, 1, 1
	return m
}

// Apply transforms the straight-alpha color (r, g, b, a): each output channel is the dot product of a matrix row's first four entries with the input plus the row's fifth entry, an offset. It does not clamp.
func (m ColorMatrix) Apply(r, g, b, a float32) (float32, float32, float32, float32) {
	v := [4]float32{r, g, b, a}
	o := [4]float32{}
	for i := 0; i < 4; i++ {
		o[i] = m[i*5+4]
		for j := 0; j < 4; j++ {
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

// Grayscale returns a matrix that replaces red, green and blue with the color's Rec. 709 luminance, keeping alpha.
func Grayscale() ColorMatrix {
	m := ColorMatrix{}
	m[0], m[1], m[2] = .2126, .7152, .0722
	m[5], m[6], m[7] = m[0], m[1], m[2]
	m[10], m[11], m[12] = m[0], m[1], m[2]
	m[18] = 1
	return m
}

// Brightness returns a matrix that adds v to red, green and blue.
func Brightness(v float32) ColorMatrix {
	m := IdentityColorMatrix()
	m[4], m[9], m[14] = v, v, v
	return m
}

// Invert returns a matrix that inverts red, green and blue, keeping alpha.
func Invert() ColorMatrix {
	m := IdentityColorMatrix()
	m[0], m[6], m[12] = -1, -1, -1
	m[4], m[9], m[14] = 1, 1, 1
	return m
}

// HueRotate returns a matrix that rotates the hue by rad radians, keeping luminance approximately.
func HueRotate(rad float32) ColorMatrix {
	c, s := float32(math.Cos(float64(rad))), float32(math.Sin(float64(rad)))
	return ColorMatrix{.213 + .787*c - .213*s, .715 - .715*c - .715*s, .072 - .072*c + .928*s, 0, 0, .213 - .213*c + .143*s, .715 + .285*c + .140*s, .072 - .072*c - .283*s, 0, 0, .213 - .213*c - .787*s, .715 - .715*c + .715*s, .072 + .928*c + .072*s, 0, 0, 0, 0, 0, 1, 0}
}

func finiteCM(v float32) float32 {
	if !finite(v) {
		return 0
	}
	if v == 0 {
		return 0
	}
	return v
}

func sanitizeColorMatrix(m ColorMatrix) ColorMatrix {
	var out ColorMatrix
	for i := range m {
		out[i] = finiteCM(m[i])
	}
	return out
}

func isIdentityColorMatrix(m ColorMatrix) bool {
	return m == IdentityColorMatrix()
}

// tintColorMatrix builds the straight-alpha diagonal ColorMatrix equivalent to
// multiplying by Sprite.Tint, allowing Tint to compose before ColorMatrix on
// the GPU ColorMatrix path (matching CPU and Sprite.Effect ordering).
func tintColorMatrix(c core.Color) ColorMatrix {
	r, g, b, a := c.Components()
	var m ColorMatrix
	m[0] = float32(r)
	m[6] = float32(g)
	m[12] = float32(b)
	m[18] = float32(a)
	return m
}

func colorMatrixUniforms(m ColorMatrix) core.Uniforms {
	s := sanitizeColorMatrix(m)
	return core.Uniforms{
		"Row0":   []float64{float64(s[0]), float64(s[1]), float64(s[2]), float64(s[3])},
		"Row1":   []float64{float64(s[5]), float64(s[6]), float64(s[7]), float64(s[8])},
		"Row2":   []float64{float64(s[10]), float64(s[11]), float64(s[12]), float64(s[13])},
		"Row3":   []float64{float64(s[15]), float64(s[16]), float64(s[17]), float64(s[18])},
		"Offset": []float64{float64(s[4]), float64(s[9]), float64(s[14]), float64(s[19])},
	}
}

// applyColorMatrixPremul transforms premultiplied RGBA in [0, 1] through m (unpremultiplying
// before applying the straight-alpha matrix, clamping to [0, 1], and re-premultiplying).
func applyColorMatrixPremul(pr, pg, pb, pa float64, m ColorMatrix) (float64, float64, float64, float64) {
	a := clampUnit(pa)
	var r, g, b float64
	if a > 1e-5 {
		r = clampUnit(pr / a)
		g = clampUnit(pg / a)
		b = clampUnit(pb / a)
	}
	outR := clampUnit(float64(m[0])*r + float64(m[1])*g + float64(m[2])*b + float64(m[3])*a + float64(m[4]))
	outG := clampUnit(float64(m[5])*r + float64(m[6])*g + float64(m[7])*b + float64(m[8])*a + float64(m[9]))
	outB := clampUnit(float64(m[10])*r + float64(m[11])*g + float64(m[12])*b + float64(m[13])*a + float64(m[14]))
	outA := clampUnit(float64(m[15])*r + float64(m[16])*g + float64(m[17])*b + float64(m[18])*a + float64(m[19]))
	return outR * outA, outG * outA, outB * outA, outA
}

// colorMatrixSetShaderSource shades DrawAtlas/DrawImage ops under Drawing.SetShader.
const colorMatrixSetShaderSource = `package main

var Row0 vec4
var Row1 vec4
var Row2 vec4
var Row3 vec4
var Offset vec4

func Fragment(dst vec4, pos vec2) vec4 {
	c := image0At(dst.xy)
	a := clamp(c.a, 0.0, 1.0)
	rgb := vec3(0.0)
	if a > 0.00001 {
		rgb = clamp(c.rgb/a, 0.0, 1.0)
	}
	src := vec4(rgb, a)
	outR := clamp(dot(Row0, src)+Offset.x, 0.0, 1.0)
	outG := clamp(dot(Row1, src)+Offset.y, 0.0, 1.0)
	outB := clamp(dot(Row2, src)+Offset.z, 0.0, 1.0)
	outA := clamp(dot(Row3, src)+Offset.w, 0.0, 1.0)
	return vec4(outR*outA, outG*outA, outB*outA, outA)
}
`

// colorMatrixDrawShaderSource shades full-rect DrawShader passes (used by ColorMatrixFilter).
const colorMatrixDrawShaderSource = `package main

var Row0 vec4
var Row1 vec4
var Row2 vec4
var Row3 vec4
var Offset vec4

func Fragment(dst vec4, pos vec2) vec4 {
	sz := max(rectSize(), vec2(1.0))
	uv := pos / sz
	c := image0At(uv * image0Size())
	a := clamp(c.a, 0.0, 1.0)
	rgb := vec3(0.0)
	if a > 0.00001 {
		rgb = clamp(c.rgb/a, 0.0, 1.0)
	}
	src := vec4(rgb, a)
	outR := clamp(dot(Row0, src)+Offset.x, 0.0, 1.0)
	outG := clamp(dot(Row1, src)+Offset.y, 0.0, 1.0)
	outB := clamp(dot(Row2, src)+Offset.z, 0.0, 1.0)
	outA := clamp(dot(Row3, src)+Offset.w, 0.0, 1.0)
	return vec4(outR*outA, outG*outA, outB*outA, outA)
}
`

var (
	colorMatrixSetProgMu   sync.Mutex
	colorMatrixSetProg     *core.ShaderProgram
	colorMatrixSetProgErr  error
	colorMatrixSetProgDone bool

	colorMatrixDrawProgMu   sync.Mutex
	colorMatrixDrawProg     *core.ShaderProgram
	colorMatrixDrawProgErr  error
	colorMatrixDrawProgDone bool
)

// ColorMatrixProgram returns the compiled Kage GPU shader program used by
// Batch.Draw via Drawing.SetShader to apply a 4x5 ColorMatrix to sprites and
// DrawAtlas runs. It compiles lazily on first call.
func ColorMatrixProgram() (*core.ShaderProgram, error) {
	colorMatrixSetProgMu.Lock()
	defer colorMatrixSetProgMu.Unlock()
	if !colorMatrixSetProgDone {
		colorMatrixSetProg, colorMatrixSetProgErr = core.CompileShader(colorMatrixSetShaderSource)
		colorMatrixSetProgDone = true
	}
	return colorMatrixSetProg, colorMatrixSetProgErr
}

func colorMatrixDrawProgram() (*core.ShaderProgram, error) {
	colorMatrixDrawProgMu.Lock()
	defer colorMatrixDrawProgMu.Unlock()
	if !colorMatrixDrawProgDone {
		colorMatrixDrawProg, colorMatrixDrawProgErr = core.CompileShader(colorMatrixDrawShaderSource)
		colorMatrixDrawProgDone = true
	}
	return colorMatrixDrawProg, colorMatrixDrawProgErr
}

// Paint returns a core.ShaderPaint that applies m via Drawing.SetShader
// (binding the drawn sprite or atlas as image0). Under builds without shader
// compilation (such as -tags nsgo_noshader) it returns an error.
func (m ColorMatrix) Paint() (core.ShaderPaint, error) {
	prog, err := ColorMatrixProgram()
	if err != nil {
		return core.ShaderPaint{}, err
	}
	paint := prog.Paint(colorMatrixUniforms(m))
	registerColorMatrixReference(paint, m)
	return paint, nil
}
