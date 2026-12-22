package render3d

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// Default HDR display luminance parameters used by [ToneMapOptions] when targeting
// wide-dynamic-range output spaces ([ColorSpaceExtendedLinearSRGB], [ColorSpaceHDR10PQ],
// and [ColorSpaceHDR10HLG]) (#4282).
const (
	// DefaultPaperWhiteNits is the default SDR diffuse white luminance in cd/m²
	// (ITU-R BT.2408 reference graphics white) used for HDR output encoding.
	DefaultPaperWhiteNits float32 = 203.0

	// DefaultMaxLuminanceNits is the default peak display luminance in cd/m² used for
	// HDR highlight roll-off in [ToneMapPass] and [ApplyToneMap].
	DefaultMaxLuminanceNits float32 = 1000.0

	// scRGBReferenceWhiteNits is the luminance of 1.0 in scRGB ([ColorSpaceExtendedLinearSRGB]).
	scRGBReferenceWhiteNits float32 = 80.0

	// pqMaxLuminanceNits is the peak luminance (10000 nits) represented by 1.0 in SMPTE ST 2084 PQ.
	pqMaxLuminanceNits float32 = 10000.0
)

// ColorSpace selects the output color primaries and opto-electronic transfer function
// (OETF) emitted by [ToneMapPass] and [ApplyToneMap] (#4282).
type ColorSpace uint8

const (
	// ColorSpaceAuto resolves automatically from [gpu.Device.SurfaceColorSpace] and the
	// target texture format in [ToneMapPass] (preventing double gamma on sRGB targets),
	// or defaults to [ColorSpaceSRGB] (or [ColorSpaceLinearSRGB] when LinearOutput is true)
	// in [ApplyToneMap] and [AppendToneMapUniforms].
	ColorSpaceAuto ColorSpace = iota
	// ColorSpaceLinearSRGB emits linear-light Rec.709 / sRGB primaries clamped to [0, 1].
	ColorSpaceLinearSRGB
	// ColorSpaceSRGB emits Rec.709 / sRGB primaries encoded with the IEC 61966-2-1 sRGB
	// OETF (or linear Rec.709 when drawing into a hardware sRGB target so hardware encodes once).
	ColorSpaceSRGB
	// ColorSpaceLinearDisplayP3 emits linear-light Display-P3 primaries clamped to [0, 1].
	ColorSpaceLinearDisplayP3
	// ColorSpaceDisplayP3 emits Display-P3 primaries encoded with the sRGB OETF (or linear
	// Display-P3 when drawing into a hardware sRGB target so hardware encodes once).
	ColorSpaceDisplayP3
	// ColorSpaceExtendedLinearSRGB emits extended-range linear Rec.709 / scRGB where
	// 1.0 equals 80 nits (scaled by PaperWhiteNits / 80.0), preserving values > 1.0 for
	// HDR highlights and < 0.0 for wide-gamut colors.
	ColorSpaceExtendedLinearSRGB
	// ColorSpaceHDR10PQ emits ITU-R BT.2020 primaries encoded with the SMPTE ST 2084 PQ
	// OETF normalized to 10000 nits using PaperWhiteNits and MaxLuminanceNits.
	ColorSpaceHDR10PQ
	// ColorSpaceHDR10HLG emits ITU-R BT.2020 primaries encoded with the ARIB STD-B67 /
	// ITU-R BT.2100 Hybrid Log-Gamma (HLG) OETF normalized to MaxLuminanceNits.
	ColorSpaceHDR10HLG
)

// Valid reports whether cs is a known [ColorSpace].
func (cs ColorSpace) Valid() bool {
	return cs <= ColorSpaceHDR10HLG
}

// String returns the canonical lower-case name of cs, or "unknown" for out-of-range values.
func (cs ColorSpace) String() string {
	switch cs {
	case ColorSpaceAuto:
		return "auto"
	case ColorSpaceLinearSRGB:
		return "linear-srgb"
	case ColorSpaceSRGB:
		return "srgb"
	case ColorSpaceLinearDisplayP3:
		return "linear-display-p3"
	case ColorSpaceDisplayP3:
		return "display-p3"
	case ColorSpaceExtendedLinearSRGB:
		return "extended-linear-srgb"
	case ColorSpaceHDR10PQ:
		return "hdr10-pq"
	case ColorSpaceHDR10HLG:
		return "hdr10-hlg"
	default:
		return "unknown"
	}
}

// IsHDR reports whether cs is an HDR / extended-dynamic-range output color space.
func (cs ColorSpace) IsHDR() bool {
	return cs == ColorSpaceExtendedLinearSRGB || cs == ColorSpaceHDR10PQ || cs == ColorSpaceHDR10HLG
}

// IsLinear reports whether cs outputs linear light without a non-linear OETF.
func (cs ColorSpace) IsLinear() bool {
	return cs == ColorSpaceLinearSRGB || cs == ColorSpaceLinearDisplayP3 || cs == ColorSpaceExtendedLinearSRGB
}

// IsWideGamut reports whether cs uses wider primaries or extended range beyond SDR sRGB.
func (cs ColorSpace) IsWideGamut() bool {
	return cs == ColorSpaceLinearDisplayP3 || cs == ColorSpaceDisplayP3 || cs.IsHDR()
}

// ColorSpaceFromGPU maps an NSGo [gpu.ColorSpace] reported by [gpu.Device.SurfaceColorSpace]
// to the corresponding [ColorSpace]. Unknown or default values map to [ColorSpaceSRGB].
func ColorSpaceFromGPU(cs gpu.ColorSpace) ColorSpace {
	switch cs {
	case gpu.ColorSpaceDisplayP3:
		return ColorSpaceDisplayP3
	case gpu.ColorSpaceExtendedLinearSRGB:
		return ColorSpaceExtendedLinearSRGB
	case gpu.ColorSpaceHDR10PQ:
		return ColorSpaceHDR10PQ
	case gpu.ColorSpaceHDR10HLG:
		return ColorSpaceHDR10HLG
	default:
		return ColorSpaceSRGB
	}
}

// resolveColorSpaceForTarget resolves opts.OutputColorSpace against a swapchain color space
// and render target format, enforcing hardware-sRGB no-double-gamma rules.
func resolveColorSpaceForTarget(opts ToneMapOptions, surfCS gpu.ColorSpace, dstFmt gpu.TextureFormat) ColorSpace {
	cs := opts.OutputColorSpace
	if !cs.Valid() {
		cs = ColorSpaceAuto
	}
	if cs == ColorSpaceAuto {
		if opts.LinearOutput {
			cs = ColorSpaceLinearSRGB
		} else if dstFmt == gpu.FormatUndefined {
			cs = ColorSpaceSRGB
		} else {
			mapped := ColorSpaceFromGPU(surfCS)
			switch {
			case mapped == ColorSpaceExtendedLinearSRGB && !dstFmt.IsFloat():
				cs = ColorSpaceSRGB
			case (mapped == ColorSpaceHDR10PQ || mapped == ColorSpaceHDR10HLG) && dstFmt != gpu.FormatRGB10A2Unorm && !dstFmt.IsFloat():
				cs = ColorSpaceSRGB
			default:
				cs = mapped
			}
		}
	} else if opts.LinearOutput {
		switch cs {
		case ColorSpaceSRGB:
			cs = ColorSpaceLinearSRGB
		case ColorSpaceDisplayP3:
			cs = ColorSpaceLinearDisplayP3
		}
	}
	if dstFmt.IsSRGB() {
		// Hardware sRGB targets apply linear-to-sRGB OETF on write; emit linear light
		// in the target's primaries so gamma encoding is applied exactly once.
		switch cs {
		case ColorSpaceSRGB:
			cs = ColorSpaceLinearSRGB
		case ColorSpaceDisplayP3:
			cs = ColorSpaceLinearDisplayP3
		}
	}
	return cs
}

// ResolveColorSpace resolves opts.OutputColorSpace against an explicit swapchain
// surfaceColorSpace and targetFormat, applying hardware-sRGB no-double-gamma rules.
func ResolveColorSpace(opts ToneMapOptions, surfaceColorSpace gpu.ColorSpace, targetFormat gpu.TextureFormat) ColorSpace {
	return resolveColorSpaceForTarget(opts.Normalized(), surfaceColorSpace, targetFormat)
}

// ResolveOutputColorSpace reports the concrete [ColorSpace] that [ToneMapPass] will emit
// for opts when rendering into targetFormat on dev (passing nil dev or [gpu.FormatUndefined]
// evaluates the CPU reference resolution).
func ResolveOutputColorSpace(opts ToneMapOptions, dev *gpu.Device, targetFormat gpu.TextureFormat) ColorSpace {
	surfCS := gpu.ColorSpaceSRGB
	if dev != nil {
		surfCS = dev.SurfaceColorSpace()
		if targetFormat == gpu.FormatUndefined {
			targetFormat = dev.SurfaceFormat()
		}
	}
	return resolveColorSpaceForTarget(opts.Normalized(), surfCS, targetFormat)
}

// LinearSRGBToDisplayP3 converts linear-light Rec.709 / sRGB primaries to linear-light
// Display-P3 primaries (both D65 white point), matching linear_srgb_to_display_p3 in [ToneMapWGSL].
func LinearSRGBToDisplayP3(rgb math3d.Vec3) math3d.Vec3 {
	return math3d.Vec3{
		X: 0.82246197*rgb.X + 0.17753803*rgb.Y,
		Y: 0.03319420*rgb.X + 0.96680580*rgb.Y,
		Z: 0.01708263*rgb.X + 0.07239744*rgb.Y + 0.91051993*rgb.Z,
	}
}

// DisplayP3ToLinearSRGB converts linear-light Display-P3 primaries to linear-light
// Rec.709 / sRGB primaries (both D65 white point); it is the inverse of [LinearSRGBToDisplayP3].
func DisplayP3ToLinearSRGB(rgb math3d.Vec3) math3d.Vec3 {
	return math3d.Vec3{
		X: 1.22494018*rgb.X - 0.22494018*rgb.Y,
		Y: -0.04205695*rgb.X + 1.04205695*rgb.Y,
		Z: -0.01963755*rgb.X - 0.07863605*rgb.Y + 1.09827360*rgb.Z,
	}
}

// LinearSRGBToRec2020 converts linear-light Rec.709 / sRGB primaries to linear-light
// ITU-R BT.2020 primaries (both D65 white point), matching linear_srgb_to_rec2020 in [ToneMapWGSL].
func LinearSRGBToRec2020(rgb math3d.Vec3) math3d.Vec3 {
	return math3d.Vec3{
		X: 0.62740390*rgb.X + 0.32928304*rgb.Y + 0.04331307*rgb.Z,
		Y: 0.06909729*rgb.X + 0.91954040*rgb.Y + 0.01136232*rgb.Z,
		Z: 0.01639144*rgb.X + 0.08801331*rgb.Y + 0.89559525*rgb.Z,
	}
}

// Rec2020ToLinearSRGB converts linear-light ITU-R BT.2020 primaries to linear-light
// Rec.709 / sRGB primaries (both D65 white point); it is the inverse of [LinearSRGBToRec2020].
func Rec2020ToLinearSRGB(rgb math3d.Vec3) math3d.Vec3 {
	return math3d.Vec3{
		X: 1.66049100*rgb.X - 0.58764114*rgb.Y - 0.07284986*rgb.Z,
		Y: -0.12455047*rgb.X + 1.13289990*rgb.Y - 0.00834942*rgb.Z,
		Z: -0.01815076*rgb.X - 0.10057890*rgb.Y + 1.11872966*rgb.Z,
	}
}

// SMPTE ST 2084 / ITU-R BT.2100 PQ transfer constants.
const (
	pqM1 = 2610.0 / 16384.0
	pqM2 = 2523.0 / 4096.0 * 128.0
	pqC1 = 3424.0 / 4096.0
	pqC2 = 2413.0 / 4096.0 * 32.0
	pqC3 = 2392.0 / 4096.0 * 32.0
)

// LinearToPQChannel encodes a single linear luminance value normalized to 10000 nits
// (clamped to [0, 1], NaN to 0) with the SMPTE ST 2084 PQ OETF, matching linear_to_pq_scalar
// in [ToneMapWGSL].
func LinearToPQChannel(c float32) float32 {
	x := clamp01(c)
	if x <= 0 {
		return 0
	}
	ym1 := math.Pow(float64(x), pqM1)
	num := pqC1 + pqC2*ym1
	den := 1.0 + pqC3*ym1
	return clamp01(float32(math.Pow(num/den, pqM2)))
}

// LinearToPQ encodes a normalized linear RGB triple (1.0 == 10000 nits, clamped to [0, 1])
// with the SMPTE ST 2084 PQ OETF.
func LinearToPQ(rgb math3d.Vec3) math3d.Vec3 {
	return math3d.Vec3{
		X: LinearToPQChannel(rgb.X),
		Y: LinearToPQChannel(rgb.Y),
		Z: LinearToPQChannel(rgb.Z),
	}
}

// PQToLinearChannel decodes a single SMPTE ST 2084 PQ signal in [0, 1] (clamped, NaN to 0)
// to linear luminance normalized to 10000 nits; it is the inverse of [LinearToPQChannel].
func PQToLinearChannel(c float32) float32 {
	x := clamp01(c)
	if x <= 0 {
		return 0
	}
	p := math.Pow(float64(x), 1.0/pqM2)
	num := p - pqC1
	if num <= 0 {
		return 0
	}
	den := pqC2 - pqC3*p
	if den <= 0 {
		return 1
	}
	return clamp01(float32(math.Pow(num/den, 1.0/pqM1)))
}

// PQToLinear decodes a SMPTE ST 2084 PQ RGB triple in [0, 1] to linear light normalized
// to 10000 nits; it is the inverse of [LinearToPQ].
func PQToLinear(rgb math3d.Vec3) math3d.Vec3 {
	return math3d.Vec3{
		X: PQToLinearChannel(rgb.X),
		Y: PQToLinearChannel(rgb.Y),
		Z: PQToLinearChannel(rgb.Z),
	}
}

// ARIB STD-B67 / ITU-R BT.2100 HLG transfer constants.
const (
	hlgA = 0.17883277
	hlgB = 0.28466892 // 1.0 - 4.0*hlgA
	hlgC = 0.55991073 // 0.5 - hlgA*ln(4.0*hlgA)
)

// LinearToHLGChannel encodes a single scene-referred linear light channel in [0, 1]
// (clamped, NaN to 0) with the ARIB STD-B67 / ITU-R BT.2100 HLG OETF, matching
// linear_to_hlg_scalar in [ToneMapWGSL].
func LinearToHLGChannel(c float32) float32 {
	x := clamp01(c)
	if x <= 0 {
		return 0
	}
	xf := float64(x)
	if xf <= 1.0/12.0 {
		return clamp01(float32(math.Sqrt(3.0 * xf)))
	}
	return clamp01(float32(hlgA*math.Log(12.0*xf-hlgB) + hlgC))
}

// LinearToHLG encodes a scene-referred linear RGB triple in [0, 1] with the ARIB STD-B67
// HLG OETF.
func LinearToHLG(rgb math3d.Vec3) math3d.Vec3 {
	return math3d.Vec3{
		X: LinearToHLGChannel(rgb.X),
		Y: LinearToHLGChannel(rgb.Y),
		Z: LinearToHLGChannel(rgb.Z),
	}
}

// HLGToLinearChannel decodes a single ARIB STD-B67 HLG signal in [0, 1] (clamped, NaN to 0)
// to scene-referred linear light in [0, 1]; it is the inverse of [LinearToHLGChannel].
func HLGToLinearChannel(c float32) float32 {
	x := clamp01(c)
	if x <= 0 {
		return 0
	}
	xf := float64(x)
	if xf <= 0.5 {
		return clamp01(float32((xf * xf) / 3.0))
	}
	return clamp01(float32((math.Exp((xf-hlgC)/hlgA) + hlgB) / 12.0))
}

// HLGToLinear decodes an ARIB STD-B67 HLG RGB triple in [0, 1] to scene-referred linear
// light; it is the inverse of [LinearToHLG].
func HLGToLinear(rgb math3d.Vec3) math3d.Vec3 {
	return math3d.Vec3{
		X: HLGToLinearChannel(rgb.X),
		Y: HLGToLinearChannel(rgb.Y),
		Z: HLGToLinearChannel(rgb.Z),
	}
}

// WhiteBalanceLMSCoeffs computes the CAT02 LMS white-balance gain multipliers for
// temperature and tint in [-1, 1] (0 = neutral D65; positive temperature warms the image,
// positive tint shifts toward magenta). Returns (1, 1, 1) when both inputs are zero.
func WhiteBalanceLMSCoeffs(temperature, tint float32) math3d.Vec3 {
	if !finite(temperature) {
		temperature = 0
	}
	if !finite(tint) {
		tint = 0
	}
	temperature = clampRange(temperature, -1, 1)
	tint = clampRange(tint, -1, 1)
	if temperature == 0 && tint == 0 {
		return math3d.Vec3{X: 1, Y: 1, Z: 1}
	}
	// Scale [-1, 1] into CIE chromaticity shift around D65 (0.31271, 0.32902).
	t1 := float64(temperature) * 0.6
	t2 := float64(tint) * 0.6
	scale := 0.05
	if t1 < 0 {
		scale = 0.1
	}
	x := 0.31271 - t1*scale
	y := 2.87*x - 3.0*x*x - 0.27509507 + t2*0.05

	X := x / y
	Y := 1.0
	Z := (1.0 - x - y) / y

	// Target illuminant in CAT02 LMS space.
	l := 0.7328*X + 0.4296*Y - 0.1624*Z
	m := -0.7036*X + 1.6975*Y + 0.0061*Z
	s := 0.0030*X + 0.0136*Y + 0.9834*Z

	// Reference D65 in CAT02 LMS space (matching LinearSRGB -> CAT02 LMS row sums).
	const (
		refL = 0.94923112
		refM = 1.03540246
		refS = 1.08743076
	)
	return math3d.Vec3{
		X: float32(refL / l),
		Y: float32(refM / m),
		Z: float32(refS / s),
	}
}

func linearSRGBToCAT02LMS(rgb math3d.Vec3) math3d.Vec3 {
	return math3d.Vec3{
		X: 0.39041037*rgb.X + 0.54991704*rgb.Y + 0.00890372*rgb.Z,
		Y: 0.07091446*rgb.X + 0.96312958*rgb.Y + 0.00135842*rgb.Z,
		Z: 0.02313899*rgb.X + 0.12801519*rgb.Y + 0.93627658*rgb.Z,
	}
}

func cat02LMSToLinearSRGB(lms math3d.Vec3) math3d.Vec3 {
	return math3d.Vec3{
		X: 2.85876546*lms.X - 1.62896685*lms.Y - 0.02482261*lms.Z,
		Y: -0.21042956*lms.X + 1.15838803*lms.Y + 0.00032045*lms.Z,
		Z: -0.04187947*lms.X - 0.11812601*lms.Y + 1.06863012*lms.Z,
	}
}
