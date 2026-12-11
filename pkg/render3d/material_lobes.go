package render3d

import (
	"math"

	"github.com/nsgo-dev/game/pkg/math3d"
)

// SheenFeature adds a KHR_materials_sheen layer: a Charlie sheen lobe (Estevez and Kulla 2017) over the base metallic-roughness BRDF, the soft grazing glow of velvet, felt, feathers and fur. A zero Color disables it.
type SheenFeature struct {
	// Color is the sheen color in linear RGB, each channel 0 or more (sheenColorFactor).
	Color [3]float32
	// Roughness is the sheen's perceptual roughness in [0, 1] (sheenRoughnessFactor); it is clamped to at least 0.07 when shaded.
	Roughness float32
}

// SubsurfaceFeature approximates light scattering under the surface, as skin, wax, fruit and thin leaves show, with the inputs of KHR_materials_diffuse_transmission and KHR_materials_volume. Amount of the diffuse light enters the surface and comes back tinted by Color: a thin surface (Radius 0) passes it to its other side as diffuse transmission, and a solid one (Radius above 0) spreads it past the terminator by energy-conserving wrap lighting of a fixed half width. The raster shaders do not scale the wrap by Radius, since that needs the surface curvature, which screen-space derivatives would give but the software rasterizer evaluates as zero. A zero Amount disables it.
type SubsurfaceFeature struct {
	// Amount is the fraction of diffuse light that scatters, in [0, 1] (diffuseTransmissionFactor).
	Amount float32
	// Color tints the scattered light in linear RGB, each channel 0 or more (diffuseTransmissionColorFactor); the zero value is black, so set it to white for untinted scattering.
	Color [3]float32
	// Radius is how far light travels under the surface in scene units (KHR_materials_volume attenuationDistance), 0 or more; 0 is a thin surface.
	Radius float32
}

// MaterialLobeUniformSize is the byte size of [MaterialLobeUniform] (48 bytes, three 16-byte vec4 blocks).
const MaterialLobeUniformSize = 48

// MaterialLobeUniform holds the per-material sheen and subsurface parameters the lobe shading functions of [MaterialFeaturesWGSL] take, laid out as the MaterialLobeUniform struct it declares.
type MaterialLobeUniform struct {
	Sheen      SheenFeature
	Subsurface SubsurfaceFeature
}

// Enabled reports whether u turns on sheen (a positive finite color channel) or subsurface (a positive finite amount).
func (u MaterialLobeUniform) Enabled() bool {
	return sheenActive(u.Sheen) || sanitizeUnit(u.Subsurface.Amount) > 0
}

// Encode writes u into dst as the 48-byte little-endian uniform block [MaterialFeaturesWGSL] declares (sheen color and roughness, subsurface color and amount, subsurface radius) and returns dst[:MaterialLobeUniformSize] without allocating. Out-of-range and non-finite inputs are clamped or zeroed so NaN and Inf never reach the GPU, and a disabled lobe encodes as zeros. It panics if len(dst) < MaterialLobeUniformSize.
func (u MaterialLobeUniform) Encode(dst []byte) []byte {
	if len(dst) < MaterialLobeUniformSize {
		panic("render3d: MaterialLobeUniform.Encode: dst shorter than MaterialLobeUniformSize")
	}
	dst = dst[:MaterialLobeUniformSize]
	var sheen, ss, radius math3d.Vec4
	if sheenActive(u.Sheen) {
		sheen = math3d.Vec4{
			X: sanitizeNonNegativeFinite(u.Sheen.Color[0]),
			Y: sanitizeNonNegativeFinite(u.Sheen.Color[1]),
			Z: sanitizeNonNegativeFinite(u.Sheen.Color[2]),
			W: sanitizeUnit(u.Sheen.Roughness),
		}
	}
	if a := sanitizeUnit(u.Subsurface.Amount); a > 0 {
		ss = math3d.Vec4{
			X: sanitizeNonNegativeFinite(u.Subsurface.Color[0]),
			Y: sanitizeNonNegativeFinite(u.Subsurface.Color[1]),
			Z: sanitizeNonNegativeFinite(u.Subsurface.Color[2]),
			W: a,
		}
		radius.X = sanitizeNonNegativeFinite(u.Subsurface.Radius)
	}
	putVec4(dst[0:], sheen)
	putVec4(dst[16:], ss)
	putVec4(dst[32:], radius)
	return dst
}

func sheenActive(s SheenFeature) bool {
	return sanitizeNonNegativeFinite(s.Color[0]) > 0 || sanitizeNonNegativeFinite(s.Color[1]) > 0 || sanitizeNonNegativeFinite(s.Color[2]) > 0
}

const minSheenRoughness = 0.07

// sheenCharlie returns the Charlie sheen distribution times the Ashikhmin (Neubelt) visibility, matching material_sheen_charlie in [MaterialFeaturesWGSL].
func sheenCharlie(ndoth, ndotv, ndotl, roughness float32) float32 {
	r := clampRange(roughness, minSheenRoughness, 1)
	invA := 1 / (r * r)
	sin2h := max(1-ndoth*ndoth, float32(1e-7))
	d := (2 + invA) * float32(math.Pow(float64(sin2h), float64(0.5*invA))) / (2 * float32(3.14159265))
	vis := 1 / max(4*(ndotl+ndotv-ndotl*ndotv), float32(1e-4))
	return d * vis
}

// sheenAlbedo returns the Charlie sheen lobe's directional albedo at ndotv by the curve fit three.js uses (IBLSheenBRDF), matching material_sheen_albedo in [MaterialFeaturesWGSL].
func sheenAlbedo(ndotv, roughness float32) float32 {
	r := clampRange(roughness, minSheenRoughness, 1)
	nv := clamp01(ndotv)
	r2 := r * r
	var a, b, c float32
	if r < 0.25 {
		a = -339.2*r2 + 161.4*r - 25.9
		b = 44.0*r2 - 23.7*r + 3.26
	} else {
		a = -8.48*r2 + 14.3*r - 9.95
		b = 1.97*r2 - 3.27*r + 0.72
		c = 0.1 * (r - 0.25)
	}
	return clamp01((float32(math.Exp(float64(a*nv+b))) + c) / float32(3.14159265))
}

func sheenMax(s SheenFeature) float32 {
	return max(sanitizeNonNegativeFinite(s.Color[0]), sanitizeNonNegativeFinite(s.Color[1]), sanitizeNonNegativeFinite(s.Color[2]))
}

// solidSubsurfaceWrap is the wrap width a solid surface (Radius above 0) scatters light around its terminator by.
const solidSubsurfaceWrap = 0.5

// subsurfaceWrap returns -1 for a thin surface (radius 0) and solidSubsurfaceWrap for a solid one, matching material_subsurface_wrap in [MaterialFeaturesWGSL].
func subsurfaceWrap(radius float32) float32 {
	if sanitizeNonNegativeFinite(radius) > 0 {
		return solidSubsurfaceWrap
	}
	return -1
}

// subsurfaceTerm returns the cosine weight of the scattered light for a light at ndotl: the back-face cosine for a thin surface (wrap < 0), otherwise the energy-conserving wrapped cosine. It matches material_subsurface_term in [MaterialFeaturesWGSL].
func subsurfaceTerm(ndotl, wrap float32) float32 {
	if wrap < 0 {
		return max(-ndotl, 0)
	}
	return max(ndotl+wrap, 0) / ((1 + wrap) * (1 + wrap))
}
