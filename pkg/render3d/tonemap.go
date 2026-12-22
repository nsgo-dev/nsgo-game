package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// Tone mapping uniform layout and bind-group constants (#250, #1389).
const (
	// ToneMapGroup is the @group index that [ToneMapWGSL] binds the HDR texture, sampler, uniform parameters, LUT texture, LUT sampler, and auto-exposure texture at.
	ToneMapGroup = 0

	// ToneMapUniformSize is the byte size of the uniform block written by [AppendToneMapUniforms] and declared by [ToneMapWGSL]: 40 little-endian float32 values (160 bytes) covering exposure, gamma, operator, auto exposure, UV region, BCS/grading flags, LUT parameters, output color space / HDR luminance range, linear white balance LMS gains, 3-way lift/gamma/gain, and hue rotation.
	ToneMapUniformSize = 160
)

// ErrInvalidHDRTarget is wrapped by errors returned when an [HDRTargetDesc] has invalid dimensions or parameters.
var ErrInvalidHDRTarget = errors.New("render3d: invalid HDR target")

// ToneMapOperator selects the HDR-to-LDR tone mapping curve applied by [ApplyToneMap] and [ToneMapPass] (#250).
type ToneMapOperator uint8

const (
	// ToneMapNone applies exposure only and clamps linear RGB to [0, 1] with no highlight roll-off.
	ToneMapNone ToneMapOperator = iota
	// ToneMapReinhard applies per-channel Reinhard compression: c / (1 + c).
	ToneMapReinhard
	// ToneMapACES applies Krzysztof Narkowicz's fitted ACES filmic curve: (c*(2.51*c + 0.03)) / (c*(2.43*c + 0.59) + 0.14).
	ToneMapACES
	// ToneMapNeutral applies the Khronos PBR Neutral tone mapper, preserving mid-tone hues and smoothly desaturating bright highlights toward white.
	ToneMapNeutral
	// ToneMapAgX applies Troy Sobotka's AgX default look (inset matrix, log2 range mapping, 6th-order polynomial sigmoid, outset matrix, and display linearization), avoiding hue skew in bright saturated highlights.
	ToneMapAgX
)

// Valid reports whether op is a known tone mapping operator.
func (op ToneMapOperator) Valid() bool {
	return op <= ToneMapAgX
}

// String returns the lower-case name of op, or "unknown" for out-of-range values.
func (op ToneMapOperator) String() string {
	switch op {
	case ToneMapNone:
		return "none"
	case ToneMapReinhard:
		return "reinhard"
	case ToneMapACES:
		return "aces"
	case ToneMapNeutral:
		return "neutral"
	case ToneMapAgX:
		return "agx"
	default:
		return "unknown"
	}
}

// ToneMapOptions configures exposure, tone mapping, display gamma encoding, color grading, and optional GPU auto exposure for [ApplyToneMap], [AppendToneMapUniforms], and [ToneMapPass] (#250, #1389).
type ToneMapOptions struct {
	// Operator selects the tone mapping curve. The zero value is [ToneMapNone]; use [DefaultToneMapOptions] for the recommended [ToneMapACES] preset.
	Operator ToneMapOperator
	// Exposure is the linear exposure multiplier applied before tone mapping. Zero renders black, so a fade to black can interpolate it down to 0; negative, NaN and infinite values are treated as 1.0 (0 EV). Compute it from photographic stops with [ExposureFromEV], and start from [DefaultToneMapOptions] so the zero value of this field does not leave the image black.
	Exposure float32
	// Gamma selects the display transfer function when LinearOutput is false: zero (or non-positive / non-finite) applies the exact IEC 61966-2-1 linear-to-sRGB OETF; a positive finite value (for example 2.2) applies power-law encoding pow(c, 1/Gamma).
	Gamma float32
	// LinearOutput skips display OETF encoding and emits tone-mapped linear RGB in [0, 1]. [ToneMapPass] automatically enables linear output when its target format is sRGB (TargetFormat.IsSRGB()) so GPU hardware encodes linear-to-sRGB exactly once without double gamma.
	LinearOutput bool
	// OutputColorSpace selects the destination color primaries and transfer function. [ColorSpaceAuto] (zero value) adapts automatically from [gpu.Device.SurfaceColorSpace] and the target texture format in [ToneMapPass], or defaults to [ColorSpaceSRGB] (or [ColorSpaceLinearSRGB] when LinearOutput is true) in [ApplyToneMap].
	OutputColorSpace ColorSpace
	// PaperWhiteNits is the SDR diffuse white reference luminance in cd/m² (nits) used when encoding HDR outputs: it places diffuse white on the [ColorSpaceHDR10PQ] absolute scale and, with MaxLuminanceNits, sets the highlight headroom of [ColorSpaceExtendedLinearSRGB] and [ColorSpaceHDR10HLG], whose 1.0 is already the display's SDR reference white. Non-positive or non-finite values default to [DefaultPaperWhiteNits] (203 nits).
	PaperWhiteNits float32
	// MaxLuminanceNits is the peak display luminance in cd/m² (nits) used for HDR highlight roll-off. Non-positive or non-finite values default to [DefaultMaxLuminanceNits] (1000 nits); values below PaperWhiteNits are raised to PaperWhiteNits.
	MaxLuminanceNits float32
	// Adjust optionally applies linear white balance, post-tone-map brightness, contrast, 3-way lift/gamma/gain, hue shift, saturation, and a 2D horizontal strip LUT. The zero value leaves colors unchanged.
	Adjust ColorAdjust
	// AutoExposure optionally multiplies Exposure on the GPU using the 1×1 adapted exposure target produced by [AutoExposurePass.Apply]. Nil uses fixed Exposure.
	AutoExposure *AutoExposurePass
}

// DefaultToneMapOptions returns the recommended HDR tone-mapping defaults: [ToneMapACES], exposure 1.0 (0 EV), and exact sRGB encoding (Gamma 0).
func DefaultToneMapOptions() ToneMapOptions {
	return ToneMapOptions{
		Operator: ToneMapACES,
		Exposure: 1.0,
	}
}

// Normalized returns a copy of o with invalid fields canonicalized identically for CPU and GPU evaluation: a negative, NaN or infinite Exposure becomes 1.0 (zero stays black), a non-positive or non-finite Gamma becomes 0 (exact sRGB), unknown Operator values become [ToneMapNone], invalid OutputColorSpace becomes [ColorSpaceAuto], non-positive or non-finite PaperWhiteNits / MaxLuminanceNits default to [DefaultPaperWhiteNits] / [DefaultMaxLuminanceNits], and Adjust is normalized via [ColorAdjust.Normalized].
func (o ToneMapOptions) Normalized() ToneMapOptions {
	if !o.Operator.Valid() {
		o.Operator = ToneMapNone
	}
	if !(o.Exposure >= 0) || isInf32(o.Exposure) {
		o.Exposure = 1.0
	}
	if !(o.Gamma > 0) || isInf32(o.Gamma) {
		o.Gamma = 0
	}
	if !o.OutputColorSpace.Valid() {
		o.OutputColorSpace = ColorSpaceAuto
	}
	if !(o.PaperWhiteNits > 0) || isInf32(o.PaperWhiteNits) {
		o.PaperWhiteNits = DefaultPaperWhiteNits
	} else if o.PaperWhiteNits > pqMaxLuminanceNits {
		o.PaperWhiteNits = pqMaxLuminanceNits
	}
	if !(o.MaxLuminanceNits > 0) || isInf32(o.MaxLuminanceNits) {
		o.MaxLuminanceNits = max(DefaultMaxLuminanceNits, o.PaperWhiteNits)
	} else {
		if o.MaxLuminanceNits < o.PaperWhiteNits {
			o.MaxLuminanceNits = o.PaperWhiteNits
		}
		if o.MaxLuminanceNits > pqMaxLuminanceNits {
			o.MaxLuminanceNits = pqMaxLuminanceNits
		}
	}
	o.Adjust = o.Adjust.Normalized()
	if o.AutoExposure != nil && !o.AutoExposure.Valid() {
		o.AutoExposure = nil
	}
	return o
}

// ExposureFromEV converts photographic exposure compensation in stops (EV) to a linear exposure multiplier 2^ev (0 -> 1.0, +1 -> 2.0, -1 -> 0.5). NaN returns 1.0, and ev is clamped to [-126, 126] (including the infinities), so the result is always finite and positive; set [ToneMapOptions].Exposure to 0 for black.
func ExposureFromEV(ev float32) float32 {
	if isNaN32(ev) {
		return 1.0
	}
	if ev < -126 {
		return float32(math.Exp2(-126))
	}
	if ev > 126 {
		return float32(math.Exp2(126))
	}
	return float32(math.Exp2(float64(ev)))
}

// ApplyToneMap evaluates the CPU reference tone-mapping, color-adjustment, and display-encoding pipeline matching [ToneMapWGSL]:
//  1. Scale linear HDR rgb by normalized Exposure and clamp it to [0, 65504], mapping NaN to 0 (sanitize_hdr in the shader).
//  2. Apply opts.Operator (None, Reinhard, ACES, Khronos PBR Neutral, or AgX).
//  3. Apply display encoding (exact sRGB or power-law pow(c, 1/Gamma)) and any active brightness/contrast/saturation adjustments in opts.Adjust. For CPU evaluation with a 3D LUT, use [ApplyToneMapWithLUT].
func ApplyToneMap(rgb math3d.Vec3, opts ToneMapOptions) math3d.Vec3 {
	return ApplyToneMapWithLUT(rgb, opts, nil, 0)
}

// ApplyToneMapWithLUT evaluates [ApplyToneMap] and additionally applies a CPU [CubeLUT] blended by lutStrength in [0, 1] after display-space color adjustments, matching [ToneMapPass] on the GPU across all [ColorSpace] targets.
func ApplyToneMapWithLUT(rgb math3d.Vec3, opts ToneMapOptions, lut *CubeLUT, lutStrength float32) math3d.Vec3 {
	n := opts.Normalized()
	cs := resolveColorSpaceForTarget(n, gpu.ColorSpaceSRGB, gpu.FormatUndefined)
	peakRatio := float32(1.0)
	if cs.IsHDR() {
		peakRatio = n.MaxLuminanceNits / n.PaperWhiteNits
		if !(peakRatio >= 1.0) || isInf32(peakRatio) {
			peakRatio = 1.0
		}
	}
	allowSigned := cs == ColorSpaceExtendedLinearSRGB && (n.Operator == ToneMapNone || n.Operator == ToneMapReinhard)

	var exposed math3d.Vec3
	if allowSigned {
		exposed = math3d.Vec3{
			X: sanitizeHDRChannelSigned(rgb.X, n.Exposure),
			Y: sanitizeHDRChannelSigned(rgb.Y, n.Exposure),
			Z: sanitizeHDRChannelSigned(rgb.Z, n.Exposure),
		}
	} else {
		exposed = math3d.Vec3{
			X: sanitizeHDRChannel(rgb.X, n.Exposure),
			Y: sanitizeHDRChannel(rgb.Y, n.Exposure),
			Z: sanitizeHDRChannel(rgb.Z, n.Exposure),
		}
	}

	if n.Adjust.hasWhiteBalance() {
		exposed = n.Adjust.ApplyLinear(exposed)
		if allowSigned {
			exposed = math3d.Vec3{
				X: sanitizeHDRChannelSigned(exposed.X, 1),
				Y: sanitizeHDRChannelSigned(exposed.Y, 1),
				Z: sanitizeHDRChannelSigned(exposed.Z, 1),
			}
		} else {
			exposed = math3d.Vec3{
				X: sanitizeHDRChannel(exposed.X, 1),
				Y: sanitizeHDRChannel(exposed.Y, 1),
				Z: sanitizeHDRChannel(exposed.Z, 1),
			}
		}
	}

	var mapped math3d.Vec3
	switch n.Operator {
	case ToneMapReinhard:
		mapped = toneMapReinhardHDRCPU(exposed, peakRatio, allowSigned)
	case ToneMapACES:
		mapped = toneMapACESHDRCPU(exposed, peakRatio)
	case ToneMapNeutral:
		mapped = toneMapNeutralHDRCPU(exposed, peakRatio)
	case ToneMapAgX:
		mapped = toneMapAgXHDRCPU(exposed, peakRatio)
	default:
		if allowSigned {
			mapped = math3d.Vec3{
				X: clampRange(exposed.X, -peakRatio, peakRatio),
				Y: clampRange(exposed.Y, -peakRatio, peakRatio),
				Z: clampRange(exposed.Z, -peakRatio, peakRatio),
			}
		} else {
			mapped = math3d.Vec3{
				X: clampRange(exposed.X, 0, peakRatio),
				Y: clampRange(exposed.Y, 0, peakRatio),
				Z: clampRange(exposed.Z, 0, peakRatio),
			}
		}
	}

	hasBCS := n.Adjust.hasBCSAdjust()
	useLUT := lut != nil && lut.Size >= MinLUTSize && lut.Size <= MaxLUTSize && len(lut.Entries) == lut.Size*lut.Size*lut.Size && finite(lutStrength) && lutStrength > 0
	if useLUT && lutStrength > 1 {
		lutStrength = 1
	}

	// Fast path for standard sRGB output (preserves exact legacy behavior and custom Gamma).
	if cs == ColorSpaceSRGB {
		var display math3d.Vec3
		if n.Gamma > 0 {
			invGamma := 1.0 / float64(n.Gamma)
			display = math3d.Vec3{
				X: safePow01(mapped.X, invGamma),
				Y: safePow01(mapped.Y, invGamma),
				Z: safePow01(mapped.Z, invGamma),
			}
		} else {
			display = LinearToSRGB(mapped)
		}
		if hasBCS {
			display = n.Adjust.Apply(display)
		}
		if useLUT {
			graded := lut.Sample(display)
			display = math3d.Vec3{
				X: display.X + (graded.X-display.X)*lutStrength,
				Y: display.Y + (graded.Y-display.Y)*lutStrength,
				Z: display.Z + (graded.Z-display.Z)*lutStrength,
			}
		}
		return display
	}

	// Optional display-space grading and LUT in working sRGB space, preserving HDR headroom.
	if hasBCS || useLUT {
		hdrScale := max(max(mapped.X, max(mapped.Y, mapped.Z)), 1.0)
		invScale := 1.0 / hdrScale
		sdrLin := math3d.Vec3{
			X: clamp01(mapped.X * invScale),
			Y: clamp01(mapped.Y * invScale),
			Z: clamp01(mapped.Z * invScale),
		}
		display := LinearToSRGB(sdrLin)
		if hasBCS {
			display = n.Adjust.Apply(display)
		}
		if useLUT {
			graded := lut.Sample(display)
			display = math3d.Vec3{
				X: display.X + (graded.X-display.X)*lutStrength,
				Y: display.Y + (graded.Y-display.Y)*lutStrength,
				Z: display.Z + (graded.Z-display.Z)*lutStrength,
			}
		}
		lin := SRGBToLinear(display)
		mapped = math3d.Vec3{X: lin.X * hdrScale, Y: lin.Y * hdrScale, Z: lin.Z * hdrScale}
	}

	switch cs {
	case ColorSpaceLinearSRGB:
		return math3d.Vec3{X: clamp01(mapped.X), Y: clamp01(mapped.Y), Z: clamp01(mapped.Z)}
	case ColorSpaceLinearDisplayP3:
		p3 := LinearSRGBToDisplayP3(math3d.Vec3{X: clamp01(mapped.X), Y: clamp01(mapped.Y), Z: clamp01(mapped.Z)})
		return math3d.Vec3{X: clamp01(p3.X), Y: clamp01(p3.Y), Z: clamp01(p3.Z)}
	case ColorSpaceDisplayP3:
		p3 := LinearSRGBToDisplayP3(math3d.Vec3{X: clamp01(mapped.X), Y: clamp01(mapped.Y), Z: clamp01(mapped.Z)})
		p3 = math3d.Vec3{X: clamp01(p3.X), Y: clamp01(p3.Y), Z: clamp01(p3.Z)}
		if n.Gamma > 0 {
			invGamma := 1.0 / float64(n.Gamma)
			return math3d.Vec3{
				X: safePow01(p3.X, invGamma),
				Y: safePow01(p3.Y, invGamma),
				Z: safePow01(p3.Z, invGamma),
			}
		}
		return LinearToSRGB(p3)
	case ColorSpaceExtendedLinearSRGB:
		// gpu.ColorSpaceExtendedLinearSRGB defines 1.0 as the SDR reference white, so paper white is emitted as 1.0.
		return mapped
	case ColorSpaceHDR10PQ:
		clamped := math3d.Vec3{X: max(mapped.X, 0), Y: max(mapped.Y, 0), Z: max(mapped.Z, 0)}
		r2020 := LinearSRGBToRec2020(clamped)
		scale := n.PaperWhiteNits / pqMaxLuminanceNits
		return LinearToPQ(math3d.Vec3{
			X: clamp01(r2020.X * scale),
			Y: clamp01(r2020.Y * scale),
			Z: clamp01(r2020.Z * scale),
		})
	case ColorSpaceHDR10HLG:
		clamped := math3d.Vec3{X: max(mapped.X, 0), Y: max(mapped.Y, 0), Z: max(mapped.Z, 0)}
		r2020 := LinearSRGBToRec2020(clamped)
		scale := 1.0 / peakRatio
		return LinearToHLG(math3d.Vec3{
			X: clamp01(r2020.X * scale),
			Y: clamp01(r2020.Y * scale),
			Z: clamp01(r2020.Z * scale),
		})
	default:
		return LinearToSRGB(mapped)
	}
}

// maxHDRChannel is the largest finite half-float value; [ToneMapWGSL] and [ApplyToneMap] clamp exposed radiance to it so overflowed RGBA16Float highlights and extreme exposures stay finite.
const maxHDRChannel = 65504

// sanitizeHDRChannel mirrors sanitize_hdr in [ToneMapWGSL]: it scales v by exposure, maps NaN and negative results (including +Inf * 0) to 0, and clamps the rest to [maxHDRChannel].
func sanitizeHDRChannel(v, exposure float32) float32 {
	x := v * exposure
	if !(x > 0) {
		return 0
	}
	return min(x, maxHDRChannel)
}

// sanitizeHDRChannelSigned mirrors sanitize_hdr_signed in [ToneMapWGSL]: it preserves negative finite values (for scRGB wide-gamut colors) while mapping NaN to 0 and clamping magnitude to [maxHDRChannel].
func sanitizeHDRChannelSigned(v, exposure float32) float32 {
	x := v * exposure
	if x > 0 {
		return min(x, maxHDRChannel)
	}
	if x < 0 {
		return max(x, -maxHDRChannel)
	}
	return 0
}

func safePow01(v float32, p float64) float32 {
	c := clamp01(v)
	if c <= 0 {
		return 0
	}
	return float32(math.Pow(float64(c), p))
}

func toneMapReinhardHDRCPU(c math3d.Vec3, peakRatio float32, allowSigned bool) math3d.Vec3 {
	reinhard := func(x float32) float32 {
		if allowSigned && x < 0 {
			if isInf32(x) {
				return -peakRatio
			}
			return x / (1 - x/peakRatio)
		}
		if !(x > 0) {
			return 0
		}
		if isInf32(x) {
			return peakRatio
		}
		return x / (1 + x/peakRatio)
	}
	return math3d.Vec3{
		X: reinhard(c.X),
		Y: reinhard(c.Y),
		Z: reinhard(c.Z),
	}
}

// hdrShoulderExtraCPU computes a C1-smooth additive highlight extension above linear 0.5
// that leaves shadows and midtones (<= 0.5) identical to SDR across all MaxLuminanceNits
// values and asymptotes monotonically to (peakRatio - 1.0), matching hdr_shoulder_extra in [ToneMapWGSL].
func hdrShoulderExtraCPU(x, peakRatio float32) float32 {
	if !(peakRatio > 1.0) || !(x > 0.5) {
		return 0
	}
	dx := float64(x) - 0.5
	h := float64(peakRatio) - 1.0
	return float32(h * (dx * dx) / ((dx + 0.5) * (dx + h + 1.0)))
}

func toneMapACESHDRCPU(c math3d.Vec3, peakRatio float32) math3d.Vec3 {
	sdr := toneMapACESCPU(c)
	if !(peakRatio > 1.0) {
		return sdr
	}
	return math3d.Vec3{
		X: sdr.X + hdrShoulderExtraCPU(c.X, peakRatio),
		Y: sdr.Y + hdrShoulderExtraCPU(c.Y, peakRatio),
		Z: sdr.Z + hdrShoulderExtraCPU(c.Z, peakRatio),
	}
}

func toneMapAgXHDRCPU(c math3d.Vec3, peakRatio float32) math3d.Vec3 {
	sdr := toneMapAgXCPU(c)
	if !(peakRatio > 1.0) {
		return sdr
	}
	peak := max(c.X, max(c.Y, c.Z))
	if !(peak > 0.5) {
		return sdr
	}
	sdrPeak := max(sdr.X, max(sdr.Y, sdr.Z))
	if !(sdrPeak > 1e-6) {
		return sdr
	}
	extra := hdrShoulderExtraCPU(peak, peakRatio)
	scale := (sdrPeak + extra) / sdrPeak
	return math3d.Vec3{
		X: sdr.X * scale,
		Y: sdr.Y * scale,
		Z: sdr.Z * scale,
	}
}

func toneMapACESCPU(c math3d.Vec3) math3d.Vec3 {
	aces := func(x float32) float32 {
		if !(x > 0) {
			return 0
		}
		if isInf32(x) {
			return 1
		}
		const a, b, k, d, e = float64(2.51), float64(0.03), float64(2.43), float64(0.59), float64(0.14)
		xf := float64(x)
		y := (xf * (a*xf + b)) / (xf*(k*xf+d) + e)
		return clamp01(float32(y))
	}
	return math3d.Vec3{
		X: aces(c.X),
		Y: aces(c.Y),
		Z: aces(c.Z),
	}
}

func toneMapNeutralHDRCPU(c math3d.Vec3, peakRatio float32) math3d.Vec3 {
	const (
		startCompression = float64(0.76) // 0.8 - 0.04
		desaturation     = float64(0.15)
	)
	peakLimit := float64(peakRatio)
	if isInf32(c.X) || isInf32(c.Y) || isInf32(c.Z) {
		return math3d.Vec3{X: peakRatio, Y: peakRatio, Z: peakRatio}
	}
	r, g, b := float64(c.X), float64(c.Y), float64(c.Z)
	x := min(r, min(g, b))
	offset := 0.04
	if x < 0.08 {
		offset = x - 6.25*x*x
	}
	r -= offset
	g -= offset
	b -= offset

	peak := max(r, max(g, b))
	if peak < startCompression {
		return math3d.Vec3{
			X: clampRange(float32(r), 0, peakRatio),
			Y: clampRange(float32(g), 0, peakRatio),
			Z: clampRange(float32(b), 0, peakRatio),
		}
	}
	d := peakLimit - startCompression
	newPeak := peakLimit - (d*d)/(peak+d-startCompression)
	scale := newPeak / peak
	r *= scale
	g *= scale
	b *= scale

	desat := 1.0 - 1.0/(desaturation*(peak-newPeak)+1.0)
	lerp := func(a, target, t float64) float32 {
		return clampRange(float32(a*(1-t)+target*t), 0, peakRatio)
	}
	return math3d.Vec3{
		X: lerp(r, newPeak, desat),
		Y: lerp(g, newPeak, desat),
		Z: lerp(b, newPeak, desat),
	}
}

func toneMapAgXCPU(c math3d.Vec3) math3d.Vec3 {
	const (
		agxMinEV  = -12.47393
		agxMaxEV  = 4.026069
		agxRange  = 16.5 // agxMaxEV - agxMinEV
		agxMinLin = 0.0001757761
		agxMaxLin = 16.291573
	)
	// Inputs arrive from sanitizeHDRChannel, finite in [0, maxHDRChannel]; the inset matrix mixes channels before the log encoding clamps, as tonemap_agx does on the GPU.
	clampLin := func(v float32) float64 {
		if !(v > 0) {
			return 0
		}
		return float64(min(v, maxHDRChannel))
	}
	r, g, b := clampLin(c.X), clampLin(c.Y), clampLin(c.Z)
	// AgX inset matrix (linear Rec.709/sRGB -> AgX working space).
	ir := 0.84247906*r + 0.07843360*g + 0.07922375*b
	ig := 0.04232824*r + 0.87846864*g + 0.07916613*b
	ib := 0.04237565*r + 0.07843360*g + 0.87914297*b

	logEncode := func(v float64) float64 {
		if v < agxMinLin {
			v = agxMinLin
		} else if v > agxMaxLin {
			v = agxMaxLin
		}
		t := (math.Log2(v) - agxMinEV) / agxRange
		if t < 0 {
			return 0
		}
		if t > 1 {
			return 1
		}
		return t
	}
	agxPoly := func(x float64) float64 {
		x2 := x * x
		x4 := x2 * x2
		return 15.5*x4*x2 - 40.14*x4*x + 31.96*x4 - 6.868*x2*x + 0.4298*x2 + 0.1191*x - 0.00232
	}

	cr := agxPoly(logEncode(ir))
	cg := agxPoly(logEncode(ig))
	cb := agxPoly(logEncode(ib))

	// AgX outset matrix (AgX display -> Rec.709/sRGB display).
	or := 1.19687901*cr - 0.09802088*cg - 0.09902974*cb
	og := -0.05289685*cr + 1.15190313*cg - 0.09896118*cb
	ob := -0.05297164*cr - 0.09804345*cg + 1.15107367*cb

	// Convert AgX's ~2.2 display-encoded curve back to linear so the pass's configured display OETF (sRGB, custom gamma, or hardware sRGB target) applies uniformly across all operators.
	return math3d.Vec3{
		X: safePow01(float32(or), 2.2),
		Y: safePow01(float32(og), 2.2),
		Z: safePow01(float32(ob), 2.2),
	}
}

// toneMapRegion is the part of the source texture [ToneMapPass] stretches over its target: the fullscreen triangle's uv in [0, 1] is multiplied by scale and clamped to [min, max], as the dynamic resolution upscaler samples its active sub-viewport.
type toneMapRegion struct {
	scaleX, scaleY, minX, minY, maxX, maxY float32
}

// fullToneMapRegion samples the whole source texture.
var fullToneMapRegion = toneMapRegion{scaleX: 1, scaleY: 1, maxX: 1, maxY: 1}

// AppendToneMapUniforms appends the [ToneMapUniformSize] little-endian bytes matching [ToneMapWGSL]'s uniform struct, sampling the whole source texture, to dst and returns the extended slice. It allocates nothing when cap(dst)-len(dst) >= [ToneMapUniformSize].
func AppendToneMapUniforms(dst []byte, opts ToneMapOptions) []byte {
	return appendToneMapUniforms(dst, opts, fullToneMapRegion)
}

func appendToneMapUniforms(dst []byte, opts ToneMapOptions, region toneMapRegion) []byte {
	n := opts.Normalized()
	cs := resolveColorSpaceForTarget(n, gpu.ColorSpaceSRGB, gpu.FormatUndefined)
	start := len(dst)
	if cap(dst)-start < ToneMapUniformSize {
		next := make([]byte, start, start+ToneMapUniformSize)
		copy(next, dst)
		dst = next
	}
	dst = dst[:start+ToneMapUniformSize]
	out := dst[start:]

	var invGamma float32
	switch {
	case cs.IsLinear():
		invGamma = -1.0
	case n.Gamma > 0:
		invGamma = 1.0 / n.Gamma
	default:
		invGamma = 0.0
	}

	var useAutoExp float32
	if n.AutoExposure != nil && n.AutoExposure.Valid() && n.AutoExposure.hasState {
		useAutoExp = 1.0
	}

	var hasBCS float32
	if n.Adjust.hasBCSAdjust() {
		hasBCS = 1.0
	}

	var lutStrength, lutSize, invN, invN2 float32
	if n.Adjust.LUT != nil && n.Adjust.LUTStrength > 0 {
		sz := float32(n.Adjust.LUT.Height())
		lutStrength = n.Adjust.LUTStrength
		lutSize = sz
		invN = 1.0 / sz
		invN2 = 1.0 / (sz * sz)
	}

	peakRatio := float32(1.0)
	if cs.IsHDR() {
		peakRatio = n.MaxLuminanceNits / n.PaperWhiteNits
		if !(peakRatio >= 1.0) || isInf32(peakRatio) {
			peakRatio = 1.0
		}
	}

	var hasWB float32
	wb := math3d.Vec3{X: 1, Y: 1, Z: 1}
	if n.Adjust.hasWhiteBalance() {
		hasWB = 1.0
		wb = WhiteBalanceLMSCoeffs(n.Adjust.Temperature, n.Adjust.Tint)
	}

	var hasLGG float32
	invGammaLGG := [3]float32{1, 1, 1}
	gainMul := [3]float32{1, 1, 1}
	if n.Adjust.hasLGG() {
		hasLGG = 1.0
		for i := range 3 {
			if n.Adjust.Gamma[i] != 0 {
				invGammaLGG[i] = float32(1.0 / math.Max(1.0+float64(n.Adjust.Gamma[i]), 0.01))
			}
			gainMul[i] = 1.0 + n.Adjust.Gain[i]
		}
	}

	hueCos := float32(1.0)
	hueSin := float32(0.0)
	if n.Adjust.hasHueShift() {
		rad := float64(n.Adjust.HueShift) * (math.Pi / 180.0)
		hueCos = float32(math.Cos(rad))
		hueSin = float32(math.Sin(rad))
	}

	binary.LittleEndian.PutUint32(out[0:], math.Float32bits(n.Exposure))
	binary.LittleEndian.PutUint32(out[4:], math.Float32bits(invGamma))
	binary.LittleEndian.PutUint32(out[8:], math.Float32bits(float32(n.Operator)))
	binary.LittleEndian.PutUint32(out[12:], math.Float32bits(useAutoExp))
	for i, v := range [...]float32{
		region.scaleX, region.scaleY, region.minX, region.minY, region.maxX, region.maxY, 0, 0,
		n.Adjust.Brightness, n.Adjust.Contrast, n.Adjust.Saturation, hasBCS,
		lutStrength, lutSize, invN, invN2,
		float32(cs), n.PaperWhiteNits, n.MaxLuminanceNits, peakRatio,
		wb.X, wb.Y, wb.Z, hasWB,
		n.Adjust.Lift[0], n.Adjust.Lift[1], n.Adjust.Lift[2], hasLGG,
		invGammaLGG[0], invGammaLGG[1], invGammaLGG[2], hueCos,
		gainMul[0], gainMul[1], gainMul[2], hueSin,
	} {
		binary.LittleEndian.PutUint32(out[16+4*i:], math.Float32bits(v))
	}
	return dst
}

// ToneMapWGSL is the full-screen triangle WGSL shader used by [ToneMapPass].
//
// It binds the HDR source texture at @group(0) @binding(0), its sampler at @group(0) @binding(1), the [ToneMapUniformSize]-byte uniform block written by [AppendToneMapUniforms] at @group(0) @binding(2), the 2D horizontal strip LUT texture at @group(0) @binding(3), the LUT/exposure clamp sampler at @group(0) @binding(4), and the 1×1 auto-exposure state texture at @group(0) @binding(5).
//
// Entry points: vs_main (vertexless full-screen triangle via @builtin(vertex_index), drawn with pass.Draw(3, 0)) and fs_main (optional GPU auto exposure, linear white balance, operator dispatch across None/Reinhard/ACES/Neutral/AgX with HDR highlight roll-off, display-space BCS / Lift-Gamma-Gain / HueShift / manual-trilinear 2D strip LUT grading, gamut conversion to Display-P3 or Rec.2020, and sRGB / power-law / scRGB / PQ / HLG transfer encoding).
const ToneMapWGSL = `struct ToneMapParams {
	exposure: f32,
	inv_gamma: f32,
	operator_id: f32,
	use_auto_exposure: f32,
	uv_scale: vec2<f32>,
	uv_min: vec2<f32>,
	uv_max: vec2<f32>,
	_pad2: vec2<f32>,
	adjust: vec4<f32>,        // x=brightness, y=contrast, z=saturation, w=has_grade
	lut_params: vec4<f32>,    // x=lut_strength, y=lut_size, z=1/N, w=1/(N*N)
	color_space: vec4<f32>,   // x=color_space_id, y=paper_white_nits, z=max_lum_nits, w=peak_ratio
	wb_coeffs: vec4<f32>,     // xyz=CAT02 LMS gains, w=has_wb
	lift_lgg: vec4<f32>,      // xyz=lift, w=has_lgg
	gamma_hue: vec4<f32>,     // xyz=1/max(1+gamma,0.01), w=cos(hue)
	gain_hue: vec4<f32>,      // xyz=1+gain, w=sin(hue)
}

@group(0) @binding(0) var hdr_tex: texture_2d<f32>;
@group(0) @binding(1) var hdr_samp: sampler;
@group(0) @binding(2) var<uniform> params: ToneMapParams;
@group(0) @binding(3) var lut_tex: texture_2d<f32>;
@group(0) @binding(4) var lut_samp: sampler;
@group(0) @binding(5) var exp_tex: texture_2d<f32>;

struct VertexOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_main(@builtin(vertex_index) vid: u32) -> VertexOut {
	var out: VertexOut;
	var x: f32 = -1.0;
	var y: f32 = -1.0;
	if (vid == 1u) {
		x = 3.0;
	} else if (vid == 2u) {
		y = 3.0;
	}
	out.pos = vec4<f32>(x, y, 0.0, 1.0);
	out.uv = vec2<f32>((x + 1.0) * 0.5, (1.0 - y) * 0.5);
	return out;
}

fn safe_pow_scalar(x: f32, p: f32) -> f32 {
	if (x <= 0.0) {
		return 0.0;
	}
	return pow(x, p);
}

fn linear_to_srgb_scalar(x: f32) -> f32 {
	let c = clamp(x, 0.0, 1.0);
	if (c <= 0.0031308) {
		return c * 12.92;
	}
	return 1.055 * pow(c, 0.41666667) - 0.055;
}

fn linear_to_srgb_vec3(v: vec3<f32>) -> vec3<f32> {
	return vec3<f32>(
		linear_to_srgb_scalar(v.x),
		linear_to_srgb_scalar(v.y),
		linear_to_srgb_scalar(v.z),
	);
}

fn srgb_to_linear_scalar(x: f32) -> f32 {
	let c = clamp(x, 0.0, 1.0);
	if (c <= 0.04045) {
		return c / 12.92;
	}
	return pow((c + 0.055) / 1.055, 2.4);
}

fn srgb_to_linear_vec3(v: vec3<f32>) -> vec3<f32> {
	return vec3<f32>(
		srgb_to_linear_scalar(v.x),
		srgb_to_linear_scalar(v.y),
		srgb_to_linear_scalar(v.z),
	);
}

fn linear_srgb_to_display_p3(rgb: vec3<f32>) -> vec3<f32> {
	return vec3<f32>(
		0.82246197 * rgb.x + 0.17753803 * rgb.y,
		0.03319420 * rgb.x + 0.96680580 * rgb.y,
		0.01708263 * rgb.x + 0.07239744 * rgb.y + 0.91051993 * rgb.z,
	);
}

fn linear_srgb_to_rec2020(rgb: vec3<f32>) -> vec3<f32> {
	return vec3<f32>(
		0.62740390 * rgb.x + 0.32928304 * rgb.y + 0.04331307 * rgb.z,
		0.06909729 * rgb.x + 0.91954040 * rgb.y + 0.01136232 * rgb.z,
		0.01639144 * rgb.x + 0.08801331 * rgb.y + 0.89559525 * rgb.z,
	);
}

fn linear_to_pq_scalar(x: f32) -> f32 {
	let c = clamp(x, 0.0, 1.0);
	if (c <= 0.0) {
		return 0.0;
	}
	let ym1 = pow(c, 0.1593017578125);
	let num = 0.8359375 + 18.8515625 * ym1;
	let den = 1.0 + 18.6875 * ym1;
	return clamp(pow(num / den, 78.84375), 0.0, 1.0);
}

fn linear_to_hlg_scalar(x: f32) -> f32 {
	let c = clamp(x, 0.0, 1.0);
	if (c <= 0.0) {
		return 0.0;
	}
	if (c <= 0.083333336) {
		return clamp(sqrt(3.0 * c), 0.0, 1.0);
	}
	return clamp(0.17883277 * log(max(12.0 * c - 0.28466892, 0.000001)) + 0.55991073, 0.0, 1.0);
}

fn apply_white_balance(rgb: vec3<f32>, coeffs: vec3<f32>) -> vec3<f32> {
	let l = (0.39041037 * rgb.x + 0.54991704 * rgb.y + 0.00890372 * rgb.z) * coeffs.x;
	let m = (0.07091446 * rgb.x + 0.96312958 * rgb.y + 0.00135842 * rgb.z) * coeffs.y;
	let s = (0.02313899 * rgb.x + 0.12801519 * rgb.y + 0.93627658 * rgb.z) * coeffs.z;
	return vec3<f32>(
		2.85876546 * l - 1.62896685 * m - 0.02482261 * s,
		-0.21042956 * l + 1.15838803 * m + 0.00032045 * s,
		-0.04187947 * l - 0.11812601 * m + 1.06863012 * s,
	);
}

// Portable 2^ev over [-16, 16] with no exp/exp2 builtins (nsgo-dev/nsgo#2334).
fn fast_exp2_ev(ev_in: f32) -> f32 {
	let ev = clamp(ev_in, -16.0, 16.0);
	let k = floor(ev + 0.5);
	let f = ev - k;
	let x = f * 0.69314718;
	var p = 1.0 + x * (1.0 + x * (0.5 + x * (0.16666667 + x * (0.041666668 + x * 0.008333334))));
	var ki = i32(k);
	if (ki >= 16) { p = p * 65536.0; ki = ki - 16; }
	if (ki >= 8)  { p = p * 256.0;   ki = ki - 8; }
	if (ki >= 4)  { p = p * 16.0;    ki = ki - 4; }
	if (ki >= 2)  { p = p * 4.0;     ki = ki - 2; }
	if (ki >= 1)  { p = p * 2.0;     ki = ki - 1; }
	if (ki <= -16) { p = p * 0.000015258789; ki = ki + 16; }
	if (ki <= -8)  { p = p * 0.00390625;     ki = ki + 8; }
	if (ki <= -4)  { p = p * 0.0625;         ki = ki + 4; }
	if (ki <= -2)  { p = p * 0.25;           ki = ki + 2; }
	if (ki <= -1)  { p = p * 0.5;            ki = ki + 1; }
	return p;
}

fn decode_auto_exposure() -> f32 {
	let s = textureSampleLevel(exp_tex, lut_samp, vec2<f32>(0.5, 0.5), 0.0);
	let hi = floor(clamp(s.r, 0.0, 1.0) * 255.0 + 0.5);
	let lo = floor(clamp(s.g, 0.0, 1.0) * 255.0 + 0.5);
	let norm = clamp((hi * 256.0 + lo) / 65534.0, 0.0, 1.0);
	let ev = norm * 32.0 - 16.0;
	return fast_exp2_ev(ev);
}

fn apply_color_adjust(c_in: vec3<f32>, bcs: vec3<f32>) -> vec3<f32> {
	var c = clamp(c_in, vec3<f32>(0.0, 0.0, 0.0), vec3<f32>(1.0, 1.0, 1.0));
	c = c * bcs.x;
	c = (c - vec3<f32>(0.5, 0.5, 0.5)) * bcs.y + vec3<f32>(0.5, 0.5, 0.5);
	if (params.lift_lgg.w > 0.5) {
		c = clamp(c * params.gain_hue.xyz + params.lift_lgg.xyz, vec3<f32>(0.0, 0.0, 0.0), vec3<f32>(1.0, 1.0, 1.0));
		if (params.gamma_hue.x != 1.0) { c.x = safe_pow_scalar(c.x, params.gamma_hue.x); }
		if (params.gamma_hue.y != 1.0) { c.y = safe_pow_scalar(c.y, params.gamma_hue.y); }
		if (params.gamma_hue.z != 1.0) { c.z = safe_pow_scalar(c.z, params.gamma_hue.z); }
	}
	if (params.gain_hue.w != 0.0 || params.gamma_hue.w != 1.0) {
		let k = 0.57735027;
		let cos_a = params.gamma_hue.w;
		let sin_a = params.gain_hue.w;
		let dot_kc = (c.x + c.y + c.z) * k;
		let proj = k * dot_kc * (1.0 - cos_a);
		c = vec3<f32>(
			c.x * cos_a + k * (c.z - c.y) * sin_a + proj,
			c.y * cos_a + k * (c.x - c.z) * sin_a + proj,
			c.z * cos_a + k * (c.y - c.x) * sin_a + proj,
		);
	}
	let luma = 0.2126 * c.x + 0.7152 * c.y + 0.0722 * c.z;
	c = mix(vec3<f32>(luma, luma, luma), c, bcs.z);
	return clamp(c, vec3<f32>(0.0, 0.0, 0.0), vec3<f32>(1.0, 1.0, 1.0));
}

fn sample_lut_2d(color: vec3<f32>, lut_size: f32, inv_n: f32, inv_n2: f32) -> vec3<f32> {
	let c = clamp(color, vec3<f32>(0.0, 0.0, 0.0), vec3<f32>(1.0, 1.0, 1.0));
	let max_idx = lut_size - 1.0;
	let b_scaled = c.z * max_idx;
	let slice0 = floor(b_scaled);
	let slice1 = min(slice0 + 1.0, max_idx);
	let b_frac = b_scaled - slice0;
	let r_offset = 0.5 + c.x * max_idx;
	let v = (0.5 + c.y * max_idx) * inv_n;
	let u0 = (slice0 * lut_size + r_offset) * inv_n2;
	let u1 = (slice1 * lut_size + r_offset) * inv_n2;
	let col0 = textureSampleLevel(lut_tex, lut_samp, vec2<f32>(u0, v), 0.0).xyz;
	let col1 = textureSampleLevel(lut_tex, lut_samp, vec2<f32>(u1, v), 0.0).xyz;
	return mix(col0, col1, b_frac);
}

fn tonemap_reinhard_hdr(c: vec3<f32>, peak_ratio: f32) -> vec3<f32> {
	let inv_p = 1.0 / peak_ratio;
	return c / (vec3<f32>(1.0, 1.0, 1.0) + abs(c) * inv_p);
}

fn hdr_shoulder_extra(x: f32, peak_ratio: f32) -> f32 {
	if (peak_ratio <= 1.0 || x <= 0.5) {
		return 0.0;
	}
	let dx = x - 0.5;
	let h = peak_ratio - 1.0;
	return h * (dx * dx) / ((dx + 0.5) * (dx + h + 1.0));
}

fn tonemap_aces_hdr(c: vec3<f32>, peak_ratio: f32) -> vec3<f32> {
	let sdr = tonemap_aces(c);
	if (peak_ratio <= 1.0) {
		return sdr;
	}
	return vec3<f32>(
		sdr.x + hdr_shoulder_extra(c.x, peak_ratio),
		sdr.y + hdr_shoulder_extra(c.y, peak_ratio),
		sdr.z + hdr_shoulder_extra(c.z, peak_ratio),
	);
}

fn tonemap_aces(c: vec3<f32>) -> vec3<f32> {
	let num = c * (2.51 * c + vec3<f32>(0.03, 0.03, 0.03));
	let den = c * (2.43 * c + vec3<f32>(0.59, 0.59, 0.59)) + vec3<f32>(0.14, 0.14, 0.14);
	return clamp(num / den, vec3<f32>(0.0, 0.0, 0.0), vec3<f32>(1.0, 1.0, 1.0));
}

fn tonemap_neutral_hdr(color: vec3<f32>, peak_ratio: f32) -> vec3<f32> {
	let start_compression = 0.76;
	let desaturation = 0.15;
	let x = min(color.x, min(color.y, color.z));
	var offset: f32 = 0.04;
	if (x < 0.08) {
		offset = x - 6.25 * x * x;
	}
	var c = color - vec3<f32>(offset, offset, offset);
	let peak = max(c.x, max(c.y, c.z));
	let zero3 = vec3<f32>(0.0, 0.0, 0.0);
	let peak3 = vec3<f32>(peak_ratio, peak_ratio, peak_ratio);
	if (peak < start_compression) {
		return clamp(c, zero3, peak3);
	}
	let d = peak_ratio - start_compression;
	let new_peak = peak_ratio - (d * d) / (peak + d - start_compression);
	c = c * (new_peak / peak);
	let g = 1.0 - 1.0 / (desaturation * (peak - new_peak) + 1.0);
	return clamp(mix(c, vec3<f32>(new_peak, new_peak, new_peak), vec3<f32>(g, g, g)), zero3, peak3);
}

// fast_log2_agx computes log2 over AgX's input range with power-of-two range reduction and an atanh series, because NSGo v0.3.0's software GPU has no case for the log2, exp2, log and exp builtins and silently returns 0 for them (nsgo-dev/nsgo#2334).
fn fast_log2_agx(v: f32) -> f32 {
	var m = clamp(v, 0.0001757761, 16.291573);
	var e: f32 = 0.0;
	if (m >= 16.0) {
		m = m * 0.0625;
		e = e + 4.0;
	}
	if (m >= 4.0) {
		m = m * 0.25;
		e = e + 2.0;
	}
	if (m >= 2.0) {
		m = m * 0.5;
		e = e + 1.0;
	}
	if (m < 0.00390625) {
		m = m * 256.0;
		e = e - 8.0;
	}
	if (m < 0.0625) {
		m = m * 16.0;
		e = e - 4.0;
	}
	if (m < 0.25) {
		m = m * 4.0;
		e = e - 2.0;
	}
	if (m < 0.5) {
		m = m * 2.0;
		e = e - 1.0;
	}
	if (m < 1.0) {
		m = m * 2.0;
		e = e - 1.0;
	}
	if (m >= 1.41421356) {
		m = m * 0.5;
		e = e + 1.0;
	}
	let t = (m - 1.0) / (m + 1.0);
	let t2 = t * t;
	let poly = 1.0 + t2 * (0.33333334 + t2 * (0.2 + t2 * 0.14285715));
	return e + 2.88539008 * t * poly;
}

fn agx_curve(x: vec3<f32>) -> vec3<f32> {
	let x2 = x * x;
	let x4 = x2 * x2;
	return 15.5 * x4 * x2
		- 40.14 * x4 * x
		+ 31.96 * x4
		- 6.868 * x2 * x
		+ 0.4298 * x2
		+ 0.1191 * x
		- vec3<f32>(0.00232, 0.00232, 0.00232);
}

fn tonemap_agx(c: vec3<f32>) -> vec3<f32> {
	let inset = vec3<f32>(
		0.84247906 * c.x + 0.07843360 * c.y + 0.07922375 * c.z,
		0.04232824 * c.x + 0.87846864 * c.y + 0.07916613 * c.z,
		0.04237565 * c.x + 0.07843360 * c.y + 0.87914297 * c.z,
	);
	let min_ev = -12.47393;
	let inv_range = 0.06060606;
	let lx = clamp((fast_log2_agx(inset.x) - min_ev) * inv_range, 0.0, 1.0);
	let ly = clamp((fast_log2_agx(inset.y) - min_ev) * inv_range, 0.0, 1.0);
	let lz = clamp((fast_log2_agx(inset.z) - min_ev) * inv_range, 0.0, 1.0);
	let curved = agx_curve(vec3<f32>(lx, ly, lz));
	let outset = vec3<f32>(
		1.19687901 * curved.x - 0.09802088 * curved.y - 0.09902974 * curved.z,
		-0.05289685 * curved.x + 1.15190313 * curved.y - 0.09896118 * curved.z,
		-0.05297164 * curved.x - 0.09804345 * curved.y + 1.15107367 * curved.z,
	);
	let clamped = clamp(outset, vec3<f32>(0.0, 0.0, 0.0), vec3<f32>(1.0, 1.0, 1.0));
	return vec3<f32>(
		safe_pow_scalar(clamped.x, 2.2),
		safe_pow_scalar(clamped.y, 2.2),
		safe_pow_scalar(clamped.z, 2.2),
	);
}

fn tonemap_agx_hdr(c: vec3<f32>, peak_ratio: f32) -> vec3<f32> {
	let sdr = tonemap_agx(c);
	if (peak_ratio <= 1.0) {
		return sdr;
	}
	let peak = max(c.x, max(c.y, c.z));
	if (peak <= 0.5) {
		return sdr;
	}
	let sdr_peak = max(sdr.x, max(sdr.y, sdr.z));
	if (sdr_peak <= 0.000001) {
		return sdr;
	}
	let extra = hdr_shoulder_extra(peak, peak_ratio);
	return sdr * ((sdr_peak + extra) / sdr_peak);
}

// sanitize_hdr maps NaN and non-positive values to 0 and clamps the rest to the largest finite half float, so overflowed RGBA16Float highlights (+Inf) and extreme exposures never reach the operators as Inf or NaN. It tests NaN with a strict comparison, which is false for NaN under IEEE 754, instead of relying on how max and min treat NaN; NSGo v0.3.0's software VM also treats NaN as equal to every value, so >= and <= would let it through there (nsgo-dev/nsgo#2335).
fn sanitize_hdr(x: f32) -> f32 {
	if (x > 0.0) {
		return min(x, 65504.0);
	}
	return 0.0;
}

fn sanitize_hdr_signed(x: f32) -> f32 {
	if (x > 0.0) {
		return min(x, 65504.0);
	}
	if (x < 0.0) {
		return max(x, -65504.0);
	}
	return 0.0;
}

@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	let src = textureSample(hdr_tex, hdr_samp, clamp(in.uv * params.uv_scale, params.uv_min, params.uv_max));
	var eff_exposure = params.exposure;
	if (params.use_auto_exposure > 0.5) {
		eff_exposure = eff_exposure * decode_auto_exposure();
	}
	let cs_id = params.color_space.x;
	let paper_white = params.color_space.y;
	let max_lum = params.color_space.z;
	let peak_ratio = max(params.color_space.w, 1.0);
	let is_scrgb = cs_id > 4.5 && cs_id < 5.5;
	let allow_signed = is_scrgb && params.operator_id < 1.5;

	let raw = src.xyz * eff_exposure;
	var exposed: vec3<f32>;
	if (allow_signed) {
		exposed = vec3<f32>(sanitize_hdr_signed(raw.x), sanitize_hdr_signed(raw.y), sanitize_hdr_signed(raw.z));
	} else {
		exposed = vec3<f32>(sanitize_hdr(raw.x), sanitize_hdr(raw.y), sanitize_hdr(raw.z));
	}

	if (params.wb_coeffs.w > 0.5) {
		let wb_col = apply_white_balance(exposed, params.wb_coeffs.xyz);
		if (allow_signed) {
			exposed = vec3<f32>(sanitize_hdr_signed(wb_col.x), sanitize_hdr_signed(wb_col.y), sanitize_hdr_signed(wb_col.z));
		} else {
			exposed = vec3<f32>(sanitize_hdr(wb_col.x), sanitize_hdr(wb_col.y), sanitize_hdr(wb_col.z));
		}
	}

	var mapped: vec3<f32>;
	let peak3 = vec3<f32>(peak_ratio, peak_ratio, peak_ratio);
	if (params.operator_id < 0.5) {
		if (allow_signed) {
			mapped = clamp(exposed, -peak3, peak3);
		} else {
			mapped = clamp(exposed, vec3<f32>(0.0, 0.0, 0.0), peak3);
		}
	} else if (params.operator_id < 1.5) {
		mapped = tonemap_reinhard_hdr(exposed, peak_ratio);
	} else if (params.operator_id < 2.5) {
		mapped = tonemap_aces_hdr(exposed, peak_ratio);
	} else if (params.operator_id < 3.5) {
		mapped = tonemap_neutral_hdr(exposed, peak_ratio);
	} else {
		mapped = tonemap_agx_hdr(exposed, peak_ratio);
	}

	let has_bcs = params.adjust.w > 0.5;
	let has_lut = params.lut_params.x > 0.0 && params.lut_params.y >= 2.0;

	// Fast path for ColorSpaceSRGB (id == 2).
	if (cs_id > 1.5 && cs_id < 2.5) {
		var display: vec3<f32>;
		if (params.inv_gamma > 0.0) {
			display = vec3<f32>(
				safe_pow_scalar(clamp(mapped.x, 0.0, 1.0), params.inv_gamma),
				safe_pow_scalar(clamp(mapped.y, 0.0, 1.0), params.inv_gamma),
				safe_pow_scalar(clamp(mapped.z, 0.0, 1.0), params.inv_gamma),
			);
		} else {
			display = linear_to_srgb_vec3(mapped);
		}
		if (has_bcs) {
			display = apply_color_adjust(display, params.adjust.xyz);
		}
		if (has_lut) {
			let lut_col = sample_lut_2d(display, params.lut_params.y, params.lut_params.z, params.lut_params.w);
			display = mix(display, lut_col, params.lut_params.x);
		}
		return vec4<f32>(display, src.w);
	}

	// Optional display-space grading and LUT in working sRGB space, preserving HDR headroom.
	if (has_bcs || has_lut) {
		let hdr_scale = max(max(mapped.x, max(mapped.y, mapped.z)), 1.0);
		let sdr_lin = clamp(mapped * (1.0 / hdr_scale), vec3<f32>(0.0, 0.0, 0.0), vec3<f32>(1.0, 1.0, 1.0));
		var display = linear_to_srgb_vec3(sdr_lin);
		if (has_bcs) {
			display = apply_color_adjust(display, params.adjust.xyz);
		}
		if (has_lut) {
			let lut_col = sample_lut_2d(display, params.lut_params.y, params.lut_params.z, params.lut_params.w);
			display = mix(display, lut_col, params.lut_params.x);
		}
		mapped = srgb_to_linear_vec3(display) * hdr_scale;
	}

	// ColorSpaceLinearSRGB (id == 1)
	if (cs_id < 1.5) {
		return vec4<f32>(clamp(mapped, vec3<f32>(0.0, 0.0, 0.0), vec3<f32>(1.0, 1.0, 1.0)), src.w);
	}
	// ColorSpaceLinearDisplayP3 (id == 3)
	if (cs_id < 3.5) {
		let p3 = linear_srgb_to_display_p3(clamp(mapped, vec3<f32>(0.0, 0.0, 0.0), vec3<f32>(1.0, 1.0, 1.0)));
		return vec4<f32>(clamp(p3, vec3<f32>(0.0, 0.0, 0.0), vec3<f32>(1.0, 1.0, 1.0)), src.w);
	}
	// ColorSpaceDisplayP3 (id == 4)
	if (cs_id < 4.5) {
		let p3 = clamp(linear_srgb_to_display_p3(clamp(mapped, vec3<f32>(0.0, 0.0, 0.0), vec3<f32>(1.0, 1.0, 1.0))), vec3<f32>(0.0, 0.0, 0.0), vec3<f32>(1.0, 1.0, 1.0));
		if (params.inv_gamma > 0.0) {
			return vec4<f32>(
				safe_pow_scalar(p3.x, params.inv_gamma),
				safe_pow_scalar(p3.y, params.inv_gamma),
				safe_pow_scalar(p3.z, params.inv_gamma),
				src.w,
			);
		}
		return vec4<f32>(linear_to_srgb_vec3(p3), src.w);
	}
	// ColorSpaceExtendedLinearSRGB (scRGB, id == 5)
	if (cs_id < 5.5) {
		return vec4<f32>(mapped, src.w);
	}
	// ColorSpaceHDR10PQ (id == 6)
	if (cs_id < 6.5) {
		let r2020 = linear_srgb_to_rec2020(max(mapped, vec3<f32>(0.0, 0.0, 0.0)));
		let pq_in = clamp(r2020 * (paper_white * 0.0001), vec3<f32>(0.0, 0.0, 0.0), vec3<f32>(1.0, 1.0, 1.0));
		return vec4<f32>(
			linear_to_pq_scalar(pq_in.x),
			linear_to_pq_scalar(pq_in.y),
			linear_to_pq_scalar(pq_in.z),
			src.w,
		);
	}
	// ColorSpaceHDR10HLG (id == 7)
	let r2020 = linear_srgb_to_rec2020(max(mapped, vec3<f32>(0.0, 0.0, 0.0)));
	let hlg_in = clamp(r2020 * (1.0 / peak_ratio), vec3<f32>(0.0, 0.0, 0.0), vec3<f32>(1.0, 1.0, 1.0));
	return vec4<f32>(
		linear_to_hlg_scalar(hlg_in.x),
		linear_to_hlg_scalar(hlg_in.y),
		linear_to_hlg_scalar(hlg_in.z),
		src.w,
	);
}
`

var compileToneMapShader = sync.OnceValues(func() (*gpu.ShaderModule, error) {
	return gpu.CompileWGSL(ToneMapWGSL)
})

// SupportsHDR reports whether dev supports rendering to and sampling from [gpu.FormatRGBA16Float] textures.
func SupportsHDR(dev *gpu.Device) bool {
	return dev != nil && dev.SupportsFormat(gpu.FormatRGBA16Float)
}

// PreferredHDRFormat returns [gpu.FormatRGBA16Float] when dev supports it, and falls back to [gpu.FormatRGBA8Unorm] otherwise.
func PreferredHDRFormat(dev *gpu.Device) gpu.TextureFormat {
	if SupportsHDR(dev) {
		return gpu.FormatRGBA16Float
	}
	return gpu.FormatRGBA8Unorm
}

// HDRTargetDesc configures [NewHDRTarget].
type HDRTargetDesc struct {
	// Label names the offscreen textures in GPU capture tools.
	Label string
	// Width and Height are the target dimensions in physical pixels. Both must be positive.
	Width  uint32
	Height uint32
	// DepthFormat optionally creates a matching depth/stencil attachment (for example [gpu.FormatDepth24Plus]). Leave [gpu.FormatUndefined] for a color-only HDR target.
	DepthFormat gpu.TextureFormat
	// SampleCount enables MSAA when > 1 (for example 4). If the device does not report [gpu.Features].MSAA4x, it falls back to 1.
	SampleCount int
	// DisableFallback prevents falling back to [gpu.FormatRGBA8Unorm] when [gpu.FormatRGBA16Float] is unsupported, returning [gpu.ErrUnsupported].
	DisableFallback bool
	// Retained opts into automatic recreation after a GPU device loss (see [gpu.RenderTargetDesc].Retained).
	Retained bool
}

// HDRTarget owns an offscreen linear floating-point [gpu.RenderTarget] ([gpu.FormatRGBA16Float] with automatic fallback to [gpu.FormatRGBA8Unorm] on devices without half-float support) for rendering 3D scenes before tone mapping (#250).
type HDRTarget struct {
	cx          *core.Scope
	dev         *gpu.Device
	rt          *gpu.RenderTarget
	format      gpu.TextureFormat
	depthFormat gpu.TextureFormat
	sampleCount int
	desc        HDRTargetDesc
	tracked     trackedResourceSet
}

// NewHDRTarget allocates an [HDRTarget] on dev scoped to cx (nil for resources the caller closes manually, as in headless tests).
//
// It prefers [gpu.FormatRGBA16Float] when [SupportsHDR](dev) is true and gracefully falls back to [gpu.FormatRGBA8Unorm] otherwise unless desc.DisableFallback is set.
func NewHDRTarget(cx *core.Scope, dev *gpu.Device, desc HDRTargetDesc) (*HDRTarget, error) {
	if desc.Width == 0 || desc.Height == 0 {
		return nil, fmt.Errorf("%w: non-positive size %dx%d", ErrInvalidHDRTarget, desc.Width, desc.Height)
	}
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	t := &HDRTarget{cx: cx, dev: dev, desc: desc}
	if err := t.allocate(dev, desc.Width, desc.Height); err != nil {
		return nil, err
	}
	return t, nil
}

func (t *HDRTarget) allocate(dev *gpu.Device, width, height uint32) error {
	samples := t.desc.SampleCount
	if samples <= 1 || !dev.Features().MSAA4x {
		samples = 1
	}
	label := t.desc.Label
	if label == "" {
		label = "render3d.hdr"
	}

	colorFormat, err := hdrColorFormat(SupportsHDR(dev), t.desc.DisableFallback)
	if err != nil {
		return err
	}

	rt, err := dev.CreateRenderTarget(t.cx, gpu.RenderTargetDesc{
		Label:       label,
		Width:       width,
		Height:      height,
		ColorFormat: colorFormat,
		DepthFormat: t.desc.DepthFormat,
		SampleCount: samples,
		Retained:    t.desc.Retained,
	})
	if retry, ok := hdrFallbackFormat(colorFormat, t.desc.DisableFallback, err); ok {
		colorFormat = retry
		rt, err = dev.CreateRenderTarget(t.cx, gpu.RenderTargetDesc{
			Label:       label,
			Width:       width,
			Height:      height,
			ColorFormat: colorFormat,
			DepthFormat: t.desc.DepthFormat,
			SampleCount: samples,
			Retained:    t.desc.Retained,
		})
	}
	if err != nil {
		return err
	}
	t.dev = dev
	t.rt = rt
	t.format = colorFormat
	t.depthFormat = t.desc.DepthFormat
	t.sampleCount = samples
	t.desc.Width = width
	t.desc.Height = height
	t.tracked.release()
	t.tracked.addRenderTarget(t.cx, label, "post_target", width, height, colorFormat, t.desc.DepthFormat, samples)
	return nil
}

// hdrColorFormat picks [NewHDRTarget]'s color format: [gpu.FormatRGBA16Float] when the device supports it, otherwise [gpu.FormatRGBA8Unorm], or [gpu.ErrUnsupported] when the fallback is disabled.
func hdrColorFormat(supportsHDR, disableFallback bool) (gpu.TextureFormat, error) {
	if supportsHDR {
		return gpu.FormatRGBA16Float, nil
	}
	if disableFallback {
		return gpu.FormatUndefined, gpu.Error{Code: gpu.ErrUnsupported, Message: "render3d: FormatRGBA16Float is unsupported on this device"}
	}
	return gpu.FormatRGBA8Unorm, nil
}

// hdrFallbackFormat reports whether creating a render target in format failed with err only because the device cannot render to RGBA16Float, and the format to retry with.
func hdrFallbackFormat(format gpu.TextureFormat, disableFallback bool, err error) (gpu.TextureFormat, bool) {
	if err == nil || format != gpu.FormatRGBA16Float || disableFallback || !errors.Is(err, gpu.ErrUnsupported) {
		return format, false
	}
	return gpu.FormatRGBA8Unorm, true
}

// RenderTarget returns the underlying [*gpu.RenderTarget].
func (t *HDRTarget) RenderTarget() *gpu.RenderTarget {
	if t == nil {
		return nil
	}
	return t.rt
}

// ColorTexture returns the resolved texture suitable for sampling in [ToneMapPass]: the MSAA resolve texture when multisampled, otherwise the color attachment texture.
func (t *HDRTarget) ColorTexture() *gpu.Texture {
	if t == nil || t.rt == nil {
		return nil
	}
	if t.rt.Resolve != nil {
		return t.rt.Resolve
	}
	return t.rt.Color
}

// ColorAttachmentTexture returns the color texture rendered into by the 3D scene pass (multisampled when SampleCount > 1).
func (t *HDRTarget) ColorAttachmentTexture() *gpu.Texture {
	if t == nil || t.rt == nil {
		return nil
	}
	return t.rt.Color
}

// DepthTexture returns the optional depth/stencil texture, or nil when created without a DepthFormat.
func (t *HDRTarget) DepthTexture() *gpu.Texture {
	if t == nil || t.rt == nil {
		return nil
	}
	return t.rt.Depth
}

// Format returns the actual color format allocated ([gpu.FormatRGBA16Float] on HDR-capable devices, or [gpu.FormatRGBA8Unorm] when fallen back).
func (t *HDRTarget) Format() gpu.TextureFormat {
	if t == nil {
		return gpu.FormatUndefined
	}
	return t.format
}

// DepthFormat returns the depth/stencil format, or [gpu.FormatUndefined] if none.
func (t *HDRTarget) DepthFormat() gpu.TextureFormat {
	if t == nil {
		return gpu.FormatUndefined
	}
	return t.depthFormat
}

// SampleCount returns the effective MSAA sample count (1 or 4).
func (t *HDRTarget) SampleCount() int {
	if t == nil {
		return 0
	}
	return t.sampleCount
}

// Width returns the target width in physical pixels.
func (t *HDRTarget) Width() uint32 {
	if t == nil || t.rt == nil {
		return 0
	}
	return t.rt.Width
}

// Height returns the target height in physical pixels.
func (t *HDRTarget) Height() uint32 {
	if t == nil || t.rt == nil {
		return 0
	}
	return t.rt.Height
}

// IsHDR reports whether the target uses a floating-point color format capable of storing linear values above 1.0 without clamping.
func (t *HDRTarget) IsHDR() bool {
	return t != nil && t.format.IsFloat()
}

// Valid reports whether the target's GPU textures are open and belong to a live device.
func (t *HDRTarget) Valid() bool {
	return t != nil && t.rt != nil && t.rt.Valid()
}

// ByteSize returns the estimated GPU memory in bytes held by the target's color, resolve, and depth attachments, for [RenderStats] and [Budget] accounting.
func (t *HDRTarget) ByteSize() uint64 {
	if t == nil || t.rt == nil {
		return 0
	}
	w, h := t.rt.Width, t.rt.Height
	samples := uint64(max(t.sampleCount, 1))
	total := t.format.ByteSize(w, h) * samples
	if t.rt.Resolve != nil {
		total += t.format.ByteSize(w, h)
	}
	if t.rt.Depth != nil && t.depthFormat != gpu.FormatUndefined {
		total += t.depthFormat.ByteSize(w, h) * samples
	}
	return total
}

// ColorAttachment returns a [gpu.ColorAttachment] configured to clear and draw into t (automatically wiring ResolveTarget when multisampled).
func (t *HDRTarget) ColorAttachment(clearColor core.Color) gpu.ColorAttachment {
	if t == nil || t.rt == nil {
		return gpu.ColorAttachment{}
	}
	return gpu.ColorAttachment{
		Texture:       t.rt.Color,
		ResolveTarget: t.rt.Resolve,
		LoadOp:        gpu.LoadClear,
		StoreOp:       gpu.StoreStore,
		ClearColor:    clearColor,
	}
}

// RenderPassDesc returns a [gpu.RenderPassDesc] targeting t's color attachment and, when present, its depth attachment.
func (t *HDRTarget) RenderPassDesc(clearColor core.Color, clearDepth float32) gpu.RenderPassDesc {
	if t == nil || t.rt == nil {
		return gpu.RenderPassDesc{}
	}
	desc := gpu.RenderPassDesc{
		Label:            t.desc.Label,
		ColorAttachments: []gpu.ColorAttachment{t.ColorAttachment(clearColor)},
	}
	if t.rt.Depth != nil {
		desc.DepthStencil = &gpu.DepthStencilAttachment{
			Texture:      t.rt.Depth,
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreDiscard,
			ClearDepth:   clearDepth,
		}
	}
	return desc
}

// Resize recreates t's attachments at width x height when the dimensions differ or the existing target is no longer valid. Pass dev (for example frame.Device()) after a device restore, or nil to reuse the original device.
func (t *HDRTarget) Resize(dev *gpu.Device, width, height uint32) error {
	if t == nil {
		return fmt.Errorf("%w: nil HDRTarget", ErrInvalidHDRTarget)
	}
	if width == 0 || height == 0 {
		return fmt.Errorf("%w: non-positive size %dx%d", ErrInvalidHDRTarget, width, height)
	}
	if dev == nil {
		dev = t.dev
	}
	if dev == nil {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if t.Valid() && t.rt.Width == width && t.rt.Height == height && t.dev == dev {
		return nil
	}
	oldRT := t.rt
	if err := t.allocate(dev, width, height); err != nil {
		return err
	}
	if oldRT != nil {
		_ = oldRT.Close()
	}
	return nil
}

// Close releases the target's GPU attachments. It is safe to call on nil or more than once.
func (t *HDRTarget) Close() error {
	if t == nil || t.rt == nil {
		return nil
	}
	t.tracked.release()
	return t.rt.Close()
}

// ToneMapPassDesc configures [NewToneMapPass].
type ToneMapPassDesc struct {
	// Label names the pass's pipeline, sampler, uniform buffer, and bind group in GPU capture tools.
	Label string
	// TargetFormat is the color format of the render pass that [ToneMapPass] draws into. [gpu.FormatUndefined] defaults to dev.SurfaceFormat(). When TargetFormat.IsSRGB() is true, [ToneMapPass] automatically outputs linear tone-mapped RGB so the hardware sRGB target encodes linear-to-sRGB once without double gamma.
	TargetFormat gpu.TextureFormat
	// DepthFormat optionally matches a render pass with a depth attachment; depth testing and depth writes stay disabled.
	DepthFormat gpu.TextureFormat
	// NearestFilter selects [gpu.FilterNearest] instead of [gpu.FilterLinear] when sampling the HDR source texture.
	NearestFilter bool
	// Retained opts the uniform buffer, sampler, bind group layout and pipeline into automatic recreation after a GPU device loss. Bind groups have no retained form; the pass rebuilds its cached one on the next draw once the old one is no longer valid.
	Retained bool
}

type toneMapBGEntry struct {
	src *gpu.Texture
	lut *gpu.Texture
	exp *gpu.Texture
	bg  *gpu.BindGroup
}

type toneMapFormatPipeline struct {
	format  gpu.TextureFormat
	noDepth bool
	pipe    *gpu.Pipeline
	trackID uint64
}

// ToneMapPass draws a full-screen triangle that samples a linear HDR texture, applies fixed or automatic exposure, linear white balance, and a configurable [ToneMapOperator] (with HDR highlight roll-off when targeting wide-dynamic-range spaces), optionally grades colors with [ColorAdjust] (display-space brightness, contrast, 3-way lift/gamma/gain, hue shift, saturation, and a 2D strip LUT), and encodes to the resolved [ColorSpace] (sRGB, Display-P3, scRGB, HDR10 PQ, or HDR10 HLG) (#250, #1389, #4282).
//
// Linear Temperature/Tint white balance runs before tone mapping and preserves signed wide-gamut scRGB values under [ToneMapNone] and [ToneMapReinhard], whereas display-space grading (Brightness, Contrast, Lift/Gamma/Gain, HueShift, Saturation) and 3D LUTs operate in [0, 1] working sRGB (preserving HDR peak headroom > 1.0 while clamping negative wide-gamut channels).
//
// A pass holds one uniform block, and NSGo applies [gpu.Device.WriteBuffer] ahead of the commands of the submission it belongs to, so every draw one ToneMapPass records into a submission uses the options of its last [ToneMapPass.Draw]. To tone-map several views with different options in one frame (split screen, a picture-in-picture camera, a photo-mode preview), create one ToneMapPass per view.
//
// [AppendToneMapUniforms] encodes the options without allocating, and the pass caches two bind groups so steady-state draws (including with a ping-ponging [AutoExposurePass]) allocate nothing; each draw still uploads the [ToneMapUniformSize]-byte block with WriteBuffer, which copies it. When created with Retained: true (along with a retained [HDRTarget]), the pass's GPU resources survive a device loss as [ToneMapPassDesc].Retained describes.
type ToneMapPass struct {
	cx           *core.Scope
	dev          *gpu.Device
	targetFormat gpu.TextureFormat
	depthFormat  gpu.TextureFormat
	label        string
	retained     bool

	uniformBuf  *gpu.Buffer
	sampler     *gpu.Sampler
	lutSampler  *gpu.Sampler
	fallbackLUT *gpu.Texture
	fallbackExp *gpu.Texture
	layout      *gpu.BindGroupLayout
	pipeline    *gpu.Pipeline
	pipeTrackID uint64
	extraPipes  []toneMapFormatPipeline

	bgCache         [2]toneMapBGEntry
	bgNext          int
	scratch         [ToneMapUniformSize]byte
	lastUniform     [ToneMapUniformSize]byte
	lastDev         *gpu.Device
	lastEpoch       uint32
	uniformUploaded bool
}

// NewToneMapPass compiles [ToneMapWGSL] (cached process-wide) and creates the uniform buffer, samplers, fallback LUT/exposure textures, bind group layout, and render pipeline on dev scoped to cx (nil for manual closing in headless tests).
func NewToneMapPass(cx *core.Scope, dev *gpu.Device, desc ToneMapPassDesc) (*ToneMapPass, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	mod, err := compileToneMapShader()
	if err != nil {
		return nil, fmt.Errorf("render3d: compile tonemap shader: %w", err)
	}

	targetFmt := desc.TargetFormat
	if targetFmt == gpu.FormatUndefined {
		targetFmt = dev.SurfaceFormat()
	}
	if targetFmt == gpu.FormatUndefined {
		targetFmt = gpu.FormatRGBA8Unorm
	}

	label := desc.Label
	if label == "" {
		label = "render3d.tonemap"
	}

	p := &ToneMapPass{
		cx:           cx,
		dev:          dev,
		targetFormat: targetFmt,
		depthFormat:  desc.DepthFormat,
		label:        label,
		retained:     desc.Retained,
	}

	initUniforms := AppendToneMapUniforms(make([]byte, 0, ToneMapUniformSize), DefaultToneMapOptions())
	if p.uniformBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    label + " uniforms",
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Data:     initUniforms,
		Retained: desc.Retained,
	}); err != nil {
		_ = p.Close()
		return nil, err
	}

	filter := gpu.FilterLinear
	if desc.NearestFilter {
		filter = gpu.FilterNearest
	}
	if p.sampler, err = dev.CreateSampler(cx, gpu.SamplerDesc{
		Label:     label + " sampler",
		MinFilter: filter,
		MagFilter: filter,
		AddressU:  gpu.AddressClampToEdge,
		AddressV:  gpu.AddressClampToEdge,
		Retained:  desc.Retained,
	}); err != nil {
		_ = p.Close()
		return nil, err
	}

	if p.lutSampler, err = dev.CreateSampler(cx, gpu.SamplerDesc{
		Label:     label + " lut sampler",
		MinFilter: gpu.FilterLinear,
		MagFilter: gpu.FilterLinear,
		AddressU:  gpu.AddressClampToEdge,
		AddressV:  gpu.AddressClampToEdge,
		Retained:  desc.Retained,
	}); err != nil {
		_ = p.Close()
		return nil, err
	}

	// 4x2 identity 2x2x2 LUT fallback (never blended when lut_strength == 0).
	id2, err := IdentityLUT(MinLUTSize)
	if err != nil {
		_ = p.Close()
		return nil, err
	}
	id2Img, err := id2.StripImage()
	if err != nil {
		_ = p.Close()
		return nil, err
	}
	if p.fallbackLUT, err = dev.CreateTexture(cx, gpu.TextureDesc{
		Label:     label + " fallback lut",
		Width:     uint32(id2Img.Bounds().Dx()),
		Height:    uint32(id2Img.Bounds().Dy()),
		MipLevels: 1,
		Format:    gpu.FormatRGBA8Unorm,
		Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
		Retained:  desc.Retained,
	}); err != nil {
		_ = p.Close()
		return nil, err
	}
	dev.WriteTextureMip(p.fallbackLUT, 0, 0, id2Img.Pix, uint32(id2Img.Stride))

	// 1x1 neutral (0 EV = 1.0 multiplier) fallback auto-exposure texture.
	if p.fallbackExp, err = dev.CreateTexture(cx, gpu.TextureDesc{
		Label:     label + " fallback exp",
		Width:     1,
		Height:    1,
		MipLevels: 1,
		Format:    gpu.FormatRGBA8Unorm,
		Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
		Retained:  desc.Retained,
	}); err != nil {
		_ = p.Close()
		return nil, err
	}
	neutralExp := encodeAutoExpBytes(0)
	dev.WriteTextureMip(p.fallbackExp, 0, 0, neutralExp[:], 4)

	if p.layout, err = dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
		Label: label + " layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
			{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			{Binding: 5, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
		},
	}); err != nil {
		_ = p.Close()
		return nil, err
	}

	pipeDesc := gpu.PipelineDesc{
		Label:    label + " pipeline",
		Vertex:   gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment: gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Layouts:  []*gpu.BindGroupLayout{ToneMapGroup: p.layout},
		Primitive: gpu.PrimitiveState{
			Topology:  gpu.TopologyTriangleList,
			FrontFace: gpu.FrontCCW,
			CullMode:  gpu.CullNone,
		},
		Targets:  []gpu.ColorTargetState{{Format: targetFmt, WriteMask: gpu.ColorWriteAll}},
		Retained: desc.Retained,
	}
	if desc.DepthFormat != gpu.FormatUndefined {
		pipeDesc.DepthStencil = &gpu.DepthStencilState{
			Format:       desc.DepthFormat,
			DepthWrite:   false,
			DepthCompare: gpu.CompareAlways,
		}
	}
	if p.pipeline, err = dev.CreatePipeline(cx, pipeDesc); err != nil {
		_ = p.Close()
		return nil, err
	}
	p.pipeTrackID = trackGPUPipeline(cx, pipeDesc.Label, "tonemap")

	return p, nil
}

// Pipeline returns the pass's tone-mapping render pipeline.
func (p *ToneMapPass) Pipeline() *gpu.Pipeline {
	if p == nil {
		return nil
	}
	return p.pipeline
}

// Layout returns the bind group layout at [ToneMapGroup].
func (p *ToneMapPass) Layout() *gpu.BindGroupLayout {
	if p == nil {
		return nil
	}
	return p.layout
}

// Sampler returns the sampler bound for reading the HDR texture.
func (p *ToneMapPass) Sampler() *gpu.Sampler {
	if p == nil {
		return nil
	}
	return p.sampler
}

// UniformBuffer returns the [ToneMapUniformSize]-byte uniform buffer.
func (p *ToneMapPass) UniformBuffer() *gpu.Buffer {
	if p == nil {
		return nil
	}
	return p.uniformBuf
}

// TargetFormat returns the color format the pass renders into.
func (p *ToneMapPass) TargetFormat() gpu.TextureFormat {
	if p == nil {
		return gpu.FormatUndefined
	}
	return p.targetFormat
}

// Valid reports whether the pass's GPU resources are open and live.
func (p *ToneMapPass) Valid() bool {
	return p != nil && p.pipeline.Valid() && p.uniformBuf.Valid() && p.sampler.Valid() &&
		p.lutSampler.Valid() && p.fallbackLUT.Valid() && p.fallbackExp.Valid() && p.layout.Valid()
}

// SetDevice updates the device reference used when a nil device is passed to [ToneMapPass.Write], [ToneMapPass.BindGroupFor], or [ToneMapPass.Draw] (for example from OnReady after a retained device restoration).
func (p *ToneMapPass) SetDevice(dev *gpu.Device) {
	if p != nil && dev != nil {
		p.dev = dev
	}
}

func (p *ToneMapPass) effectiveOptions(opts ToneMapOptions) ToneMapOptions {
	return p.effectiveOptionsForFormat(opts, p.targetFormat)
}

func (p *ToneMapPass) effectiveOptionsForFormat(opts ToneMapOptions, dstFmt gpu.TextureFormat) ToneMapOptions {
	n := opts.Normalized()
	surfCS := gpu.ColorSpaceSRGB
	if p != nil && p.dev != nil {
		surfCS = p.dev.SurfaceColorSpace()
	}
	cs := resolveColorSpaceForTarget(n, surfCS, dstFmt)
	n.OutputColorSpace = cs
	n.LinearOutput = cs.IsLinear()
	return n
}

func (p *ToneMapPass) pipelineForFormat(dev *gpu.Device, dstFmt gpu.TextureFormat, noDepth bool) (*gpu.Pipeline, error) {
	if dstFmt == gpu.FormatUndefined {
		dstFmt = p.targetFormat
	}
	if dstFmt == p.targetFormat && (!noDepth || p.depthFormat == gpu.FormatUndefined) {
		return p.pipeline, nil
	}
	for i := range p.extraPipes {
		if p.extraPipes[i].format == dstFmt && p.extraPipes[i].noDepth == noDepth && p.extraPipes[i].pipe.Valid() {
			return p.extraPipes[i].pipe, nil
		}
	}
	if dev == nil {
		dev = p.dev
	}
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	mod, err := compileToneMapShader()
	if err != nil {
		return nil, fmt.Errorf("render3d: compile tonemap shader: %w", err)
	}
	pipeLabel := p.label + " pipeline." + dstFmt.String()
	if noDepth {
		pipeLabel += ".nodepth"
	}
	pipeDesc := gpu.PipelineDesc{
		Label:    pipeLabel,
		Vertex:   gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment: gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Layouts:  []*gpu.BindGroupLayout{ToneMapGroup: p.layout},
		Primitive: gpu.PrimitiveState{
			Topology:  gpu.TopologyTriangleList,
			FrontFace: gpu.FrontCCW,
			CullMode:  gpu.CullNone,
		},
		Targets:  []gpu.ColorTargetState{{Format: dstFmt, WriteMask: gpu.ColorWriteAll}},
		Retained: p.retained,
	}
	if !noDepth && p.depthFormat != gpu.FormatUndefined {
		pipeDesc.DepthStencil = &gpu.DepthStencilState{
			Format:       p.depthFormat,
			DepthWrite:   false,
			DepthCompare: gpu.CompareAlways,
		}
	}
	var pipe *gpu.Pipeline
	var trackID uint64
	create := func() {
		pipe, err = dev.CreatePipeline(p.cx, pipeDesc)
		if err == nil {
			trackID = trackGPUPipeline(p.cx, pipeLabel, "tonemap")
		}
	}
	if p.cx != nil {
		p.cx.Run(create)
	} else {
		create()
	}
	if err != nil {
		return nil, err
	}
	for i := range p.extraPipes {
		if p.extraPipes[i].format == dstFmt && p.extraPipes[i].noDepth == noDepth {
			untrackGPUResource(p.extraPipes[i].trackID)
			p.extraPipes[i] = toneMapFormatPipeline{format: dstFmt, noDepth: noDepth, pipe: pipe, trackID: trackID}
			return pipe, nil
		}
	}
	p.extraPipes = append(p.extraPipes, toneMapFormatPipeline{format: dstFmt, noDepth: noDepth, pipe: pipe, trackID: trackID})
	return pipe, nil
}

// Write uploads opts to the pass's uniform buffer without allocating into the caller's heap (encodes into internal scratch storage). Pass dev (such as frame.Device()) after a device restore, or nil to use the pass's stored device.
func (p *ToneMapPass) Write(dev *gpu.Device, opts ToneMapOptions) {
	if !p.Valid() {
		return
	}
	if dev != nil {
		p.dev = dev
	}
	if p.dev == nil {
		return
	}
	p.write(opts, fullToneMapRegion)
}

func (p *ToneMapPass) write(opts ToneMapOptions, region toneMapRegion) {
	p.writeForFormat(opts, region, p.targetFormat)
}

func (p *ToneMapPass) writeForFormat(opts ToneMapOptions, region toneMapRegion, dstFmt gpu.TextureFormat) {
	data := appendToneMapUniforms(p.scratch[:0], p.effectiveOptionsForFormat(opts, dstFmt), region)
	epoch := p.dev.Epoch()
	if p.uniformUploaded && p.lastDev == p.dev && p.lastEpoch == epoch && p.lastUniform == p.scratch {
		return
	}
	p.dev.WriteBuffer(p.uniformBuf, 0, data)
	p.lastUniform = p.scratch
	p.lastDev = p.dev
	p.lastEpoch = epoch
	p.uniformUploaded = true
}

// BindGroupFor returns a bind group pairing src with the pass's sampler, uniform buffer, and default fallback LUT and exposure textures, caching it for steady-state reuse when src has not changed.
func (p *ToneMapPass) BindGroupFor(dev *gpu.Device, src *gpu.Texture) (*gpu.BindGroup, error) {
	return p.bindGroupFor(dev, src, nil, nil)
}

func (p *ToneMapPass) bindGroupFor(dev *gpu.Device, src, lutTex, expTex *gpu.Texture) (*gpu.BindGroup, error) {
	if !p.Valid() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: tone map pass is not valid"}
	}
	if src == nil || !src.Valid() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid source texture"}
	}
	if dev != nil {
		p.dev = dev
	}
	if p.dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if lutTex == nil || !lutTex.Valid() {
		lutTex = p.fallbackLUT
	}
	if expTex == nil || !expTex.Valid() {
		expTex = p.fallbackExp
	}
	for i := range p.bgCache {
		e := &p.bgCache[i]
		if e.src == src && e.lut == lutTex && e.exp == expTex && e.bg != nil && e.bg.Valid() {
			return e.bg, nil
		}
	}
	bg, err := p.dev.CreateBindGroupDesc(p.cx, gpu.BindGroupDesc{
		Label:  p.label + " bind group",
		Layout: p.layout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Texture: src},
			{Binding: 1, Sampler: p.sampler},
			{Binding: 2, Buffer: p.uniformBuf, Size: ToneMapUniformSize},
			{Binding: 3, Texture: lutTex},
			{Binding: 4, Sampler: p.lutSampler},
			{Binding: 5, Texture: expTex},
		},
	})
	if err != nil {
		return nil, err
	}
	slot := p.bgNext
	p.bgNext = 1 - p.bgNext
	if p.bgCache[slot].bg != nil {
		_ = p.bgCache[slot].bg.Close()
	}
	p.bgCache[slot] = toneMapBGEntry{src: src, lut: lutTex, exp: expTex, bg: bg}
	return bg, nil
}

// Draw uploads opts, binds src (plus any configured LUT and auto-exposure target, reusing cached bind groups in steady state), and records the full-screen tone-mapping triangle into pass. The options apply to every draw of this pass in the same submission (see [ToneMapPass]).
func (p *ToneMapPass) Draw(pass *gpu.RenderPass, dev *gpu.Device, src *gpu.Texture, opts ToneMapOptions) error {
	return p.drawRegion(pass, dev, src, opts, fullToneMapRegion)
}

func (p *ToneMapPass) drawRegion(pass *gpu.RenderPass, dev *gpu.Device, src *gpu.Texture, opts ToneMapOptions, region toneMapRegion) error {
	return p.drawRegionToFormat(pass, dev, src, opts, region, p.targetFormat, false)
}

func (p *ToneMapPass) drawRegionToFormat(pass *gpu.RenderPass, dev *gpu.Device, src *gpu.Texture, opts ToneMapOptions, region toneMapRegion, dstFmt gpu.TextureFormat, noDepth bool) error {
	if pass == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil render pass"}
	}
	if dstFmt == gpu.FormatUndefined {
		dstFmt = p.targetFormat
	}
	norm := opts.Normalized()
	var lutTex, expTex *gpu.Texture
	if norm.Adjust.LUT != nil && norm.Adjust.LUTStrength > 0 {
		lutTex = norm.Adjust.LUT.Texture()
	}
	if norm.AutoExposure != nil && norm.AutoExposure.hasState {
		expTex = norm.AutoExposure.ExposureTexture()
	}
	bg, err := p.bindGroupFor(dev, src, lutTex, expTex)
	if err != nil {
		return err
	}
	pipe, err := p.pipelineForFormat(dev, dstFmt, noDepth)
	if err != nil {
		return err
	}
	p.writeForFormat(norm, region, dstFmt)
	pushPassDebugGroup(pass, "render3d.post.tonemap")
	defer popPassDebugGroup(pass)
	pass.SetPipeline(pipe)
	pass.SetBindGroup(ToneMapGroup, bg)
	pass.Draw(3, 0)
	return nil
}

// DrawTarget is [ToneMapPass.Draw] for an [*HDRTarget], sampling src.ColorTexture().
func (p *ToneMapPass) DrawTarget(pass *gpu.RenderPass, dev *gpu.Device, src *HDRTarget, opts ToneMapOptions) error {
	if src == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil HDR target"}
	}
	return p.Draw(pass, dev, src.ColorTexture(), opts)
}

// DrawDynamicResolution tone-maps the active scaled sub-viewport of a [DynamicResolutionTarget] (created with an HDR ColorFormat such as [PreferredHDRFormat]) over the whole of pass, upscaling it with the pass's sampler in the same draw. Call it after [DynamicResolutionTarget.Begin3D]'s pass ends, in place of [DynamicResolutionTarget.Upscale]; the upscaler's sharpen filter is not applied. Like the upscaler, it clamps the sampled coordinates half a texel inside the scaled region so the target's unused texels never bleed in.
func (p *ToneMapPass) DrawDynamicResolution(pass *gpu.RenderPass, dev *gpu.Device, src *DynamicResolutionTarget, opts ToneMapOptions) error {
	if src == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil dynamic resolution target"}
	}
	allocW, allocH := src.AllocatedSize()
	scaledW, scaledH := src.ScaledSize()
	if allocW <= 0 || allocH <= 0 || scaledW <= 0 || scaledH <= 0 {
		return fmt.Errorf("%w: Begin3D must be called before DrawDynamicResolution", ErrInvalidDynamicResolution)
	}
	scaledW, scaledH = min(scaledW, allocW), min(scaledH, allocH)
	invW, invH := 1/float32(allocW), 1/float32(allocH)
	region := toneMapRegion{
		scaleX: float32(scaledW) * invW,
		scaleY: float32(scaledH) * invH,
		minX:   0.5 * invW,
		minY:   0.5 * invH,
		maxX:   (float32(scaledW) - 0.5) * invW,
		maxY:   (float32(scaledH) - 0.5) * invH,
	}
	return p.drawRegion(pass, dev, src.ColorTexture(), opts, region)
}

// Close releases the pass's GPU resources. It is safe to call on nil or more than once.
func (p *ToneMapPass) Close() error {
	if p == nil {
		return nil
	}
	untrackGPUResource(p.pipeTrackID)
	p.pipeTrackID = 0
	var err error
	for i := range p.extraPipes {
		untrackGPUResource(p.extraPipes[i].trackID)
		if p.extraPipes[i].pipe != nil {
			err = errors.Join(err, p.extraPipes[i].pipe.Close())
		}
	}
	p.extraPipes = nil
	for i := range p.bgCache {
		if p.bgCache[i].bg != nil {
			err = errors.Join(err, p.bgCache[i].bg.Close())
		}
		p.bgCache[i] = toneMapBGEntry{}
	}
	if p.pipeline != nil {
		err = errors.Join(err, p.pipeline.Close())
	}
	if p.layout != nil {
		err = errors.Join(err, p.layout.Close())
	}
	if p.fallbackExp != nil {
		err = errors.Join(err, p.fallbackExp.Close())
	}
	if p.fallbackLUT != nil {
		err = errors.Join(err, p.fallbackLUT.Close())
	}
	if p.lutSampler != nil {
		err = errors.Join(err, p.lutSampler.Close())
	}
	if p.sampler != nil {
		err = errors.Join(err, p.sampler.Close())
	}
	if p.uniformBuf != nil {
		err = errors.Join(err, p.uniformBuf.Close())
	}
	return err
}
