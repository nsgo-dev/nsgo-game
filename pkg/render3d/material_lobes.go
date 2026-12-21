package render3d

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// SheenFeature adds a KHR_materials_sheen layer: a Charlie sheen lobe (Estevez and Kulla 2017) over the base metallic-roughness BRDF, the soft grazing glow of velvet, felt, feathers and fur. A zero Color disables it.
type SheenFeature struct {
	// Color is the sheen color in linear RGB, each channel 0 or more (sheenColorFactor).
	Color [3]float32
	// Roughness is the sheen's perceptual roughness in [0, 1] (sheenRoughnessFactor); it is clamped to at least 0.07 when shaded.
	Roughness float32
}

// SubsurfaceFeature approximates light scattering under the surface, as skin, wax, fruit and thin leaves show, with the inputs of KHR_materials_diffuse_transmission and KHR_materials_volume. Amount of the diffuse light enters the surface and comes back tinted by Color: a thin surface (Radius 0) passes it to its other side as diffuse transmission, and a solid one (Radius above 0) spreads it past the terminator by energy-conserving wrap lighting as wide as [SubsurfaceWrap] makes it from Radius and the surface curvature. The feature shader estimates the curvature from screen-space derivatives, and shades with a fixed wrap on a device that evaluates them as zero; the CPU references, which have no neighbouring pixels, take it from [PBRMaterial].Curvature. A zero Amount disables it.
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

// solidSubsurfaceWrap is the wrap width a solid surface (Radius above 0) scatters light around its terminator by where its curvature is unknown.
const solidSubsurfaceWrap = 0.5

// UnknownCurvature is the [PBRMaterial].Curvature, and the curvature argument of [SubsurfaceWrap], of a point whose surface curvature is not known, which wraps a solid subsurface by a fixed 0.5 as the feature shader does on a device without screen-space derivatives. Any negative or NaN curvature reads the same.
const UnknownCurvature float32 = -1

// SubsurfaceWrap returns the wrap width a subsurface of the given radius scatters light around the terminator by on a surface of the given curvature, how far the unit normal turns per scene unit (1/R on a sphere of radius R): -1 for a thin surface (radius 0), and for a solid one radius times curvature, the angle light travelling radius under the surface turns through, at most 1. A negative or NaN curvature, such as [UnknownCurvature], is unknown and gives a fixed 0.5. It matches material_subsurface_wrap_curved in [MaterialFeaturesWGSL].
func SubsurfaceWrap(radius, curvature float32) float32 {
	radius = sanitizeNonNegativeFinite(radius)
	if radius <= 0 {
		return -1
	}
	if !(curvature >= 0) {
		return solidSubsurfaceWrap
	}
	return min(radius*curvature, 1)
}

// subsurfaceWrap returns the wrap width of a subsurface of the given radius where the curvature is unknown, matching material_subsurface_wrap in [MaterialFeaturesWGSL].
func subsurfaceWrap(radius float32) float32 {
	return SubsurfaceWrap(radius, UnknownCurvature)
}

// subsurfaceTerm returns the cosine weight of the scattered light for a light at ndotl: the back-face cosine for a thin surface (wrap < 0), otherwise the energy-conserving wrapped cosine. It matches material_subsurface_term in [MaterialFeaturesWGSL].
func subsurfaceTerm(ndotl, wrap float32) float32 {
	if wrap < 0 {
		return max(-ndotl, 0)
	}
	return max(ndotl+wrap, 0) / ((1 + wrap) * (1 + wrap))
}

// subsurfaceLightColor returns the color the subsurface lobe of mat returns per unit of light weighted by subsurfaceTerm: Amount of the diffuse albedo, tinted by Color, over pi. It is zero when the lobe is off.
func subsurfaceLightColor(mat PBRMaterial) math3d.Vec3 {
	a := sanitizeUnit(mat.Subsurface.Amount)
	if a <= 0 {
		return math3d.Vec3{}
	}
	w := a * (1 - clamp01(mat.Metallic)) * (1 - clamp01(mat.Transmission)) / float32(3.14159265)
	return math3d.Vec3{
		X: w * mat.BaseColor.X * sanitizeNonNegativeFinite(mat.Subsurface.Color[0]),
		Y: w * mat.BaseColor.Y * sanitizeNonNegativeFinite(mat.Subsurface.Color[1]),
		Z: w * mat.BaseColor.Z * sanitizeNonNegativeFinite(mat.Subsurface.Color[2]),
	}
}

// areaLightRadianceLobes is areaLightRadiance with mat's sheen and subsurface, matching area_light_radiance_lobes in [ClusteredFeaturesWGSL]. The diffuse share the subsurface takes is removed by scaling the base color by 1 - Amount * (1 - Metallic), which leaves a dielectric's specular unchanged. Sheen and the subsurface lobe see the rectangle as light from its center, with its radiance over the solid angle area * cos / distance^2 (at most 2 pi), which lets a thin surface catch an area light behind it: the base is scaled by sheen's albedo as [EvaluatePBR] scales it, and the sheen and subsurface terms add that light weighted as a directional light from the center would be.
func areaLightRadianceLobes(l ClusterLight, worldPos, n, v math3d.Vec3, mat PBRMaterial) math3d.Vec3 {
	ssA := sanitizeUnit(mat.Subsurface.Amount)
	sheen := sheenActive(mat.Sheen)
	if ssA <= 0 && !sheen {
		return areaLightRadiance(l, worldPos, n, v, mat)
	}
	scaled := mat
	scaled.BaseColor = mat.BaseColor.Scale(1 - ssA*(1-clamp01(mat.Metallic)))
	lo := areaLightRadiance(l, worldPos, n, v, scaled)
	ndotvRaw := n.Dot(v)
	if !l.isActive() || ndotvRaw <= 0 || l.HalfWidth <= 0 || l.HalfHeight <= 0 {
		return lo
	}
	lightN, right := l.normalizedAreaAxes()
	rel := worldPos.Sub(l.Position)
	dPlane := rel.Dot(lightN)
	distSq := rel.LenSq()
	if dPlane <= 0 || distSq <= minLightDirLenSq {
		return lo
	}
	up := right.Cross(lightN)
	toCenter := rel.Scale(-1)
	clU := clampRange(rel.Dot(right), -l.HalfWidth, l.HalfWidth)
	clV := clampRange(rel.Dot(up), -l.HalfHeight, l.HalfHeight)
	closest := toCenter.Add(right.Scale(clU)).Add(up.Scale(clV)).Len()
	window := float32(1)
	if l.Range > 0 {
		ratio := closest / l.Range
		ratio2 := ratio * ratio
		w := clamp01(1 - ratio2*ratio2)
		window = w * w
	}
	if window <= 0 {
		return lo
	}
	dist := float32(math.Sqrt(float64(distSq)))
	lc := toCenter.Scale(1 / dist)
	area := 4 * l.HalfWidth * l.HalfHeight
	omega := min(area*(dPlane/dist)/max(distSq, minPointLightDistSq), 2*float32(3.14159265))
	irr := l.Color.Scale(l.Intensity / area * window * omega)
	ndotl := n.Dot(lc)
	var extra math3d.Vec3
	if sheen {
		sr := sanitizeUnit(mat.Sheen.Roughness)
		ndotv := max(ndotvRaw, 1e-4)
		e := sheenAlbedo(ndotv, sr)
		if ndotl > 0 {
			e = max(e, sheenAlbedo(ndotl, sr))
		}
		lo = lo.Scale(1 - sheenMax(mat.Sheen)*e)
		if hRaw := v.Add(lc); ndotl > 0 && hRaw.LenSq() > 1e-8 {
			lobe := sheenCharlie(max(n.Dot(hRaw.Norm()), 0), ndotv, ndotl, sr) * ndotl
			extra = math3d.Vec3{
				X: sanitizeNonNegativeFinite(mat.Sheen.Color[0]) * lobe,
				Y: sanitizeNonNegativeFinite(mat.Sheen.Color[1]) * lobe,
				Z: sanitizeNonNegativeFinite(mat.Sheen.Color[2]) * lobe,
			}
		}
	}
	if ssA > 0 {
		extra = extra.Add(subsurfaceLightColor(mat).Scale(subsurfaceTerm(ndotl, SubsurfaceWrap(mat.Subsurface.Radius, mat.Curvature))))
	}
	return lo.Add(math3d.Vec3{X: extra.X * irr.X, Y: extra.Y * irr.Y, Z: extra.Z * irr.Z})
}

// EvaluateProbeIBLLobes is [EvaluateProbeIBL] with the sheen and subsurface of lobes, matching evaluate_probe_ibl_lobes in [ProbeIBLLobesWGSL]. Subsurface moves Amount of the diffuse image-based light into a term tinted by its Color that gathers the irradiance at the normal for a solid surface and at the reversed normal for a thin one (Radius 0), which lights a thin surface from behind. Sheen scales the result by 1 - max(sheen color) * E(N·V) and adds the sheen color times E(N·V) times the diffuse irradiance over pi, as the ambient term of [ShadePoint] does, E being the sheen's directional albedo. With both lobes off it returns EvaluateProbeIBL's result.
func EvaluateProbeIBLLobes(
	sh IrradianceSH,
	blend ProbeBlendResult,
	skyPrefilter *Cubemap,
	intensity float32,
	worldPos, normal, viewDir math3d.Vec3,
	baseColor [3]float32,
	metallic, roughness, ao float32,
	lobes MaterialLobeUniform,
) [3]float32 {
	out := EvaluateProbeIBL(sh, blend, skyPrefilter, intensity, worldPos, normal, viewDir, baseColor, metallic, roughness, ao)
	ssA := sanitizeUnit(lobes.Subsurface.Amount)
	sheen := sheenActive(lobes.Sheen)
	if (ssA <= 0 && !sheen) || !finite3(normal) || !finite3(viewDir) || normal.LenSq() < 1e-12 || viewDir.LenSq() < 1e-12 {
		return out
	}
	metallic, roughness, ao, intensity = finiteOrZero(metallic), finiteOrZero(roughness), finiteOrZero(ao), max(finiteOrZero(intensity), 0)
	n := normal.Norm()
	v := viewDir.Norm()
	scale := ao * intensity / float32(math.Pi)
	irr := sh.Evaluate(n)
	for i := range irr {
		irr[i] *= scale
	}
	if ssA > 0 {
		m := float32(clamp64(float64(metallic), 0, 1))
		rough := float32(clamp64(float64(roughness), 0, 1))
		f0 := [3]float32{0.04 + (baseColor[0]-0.04)*m, 0.04 + (baseColor[1]-0.04)*m, 0.04 + (baseColor[2]-0.04)*m}
		f := fresnelSchlickRoughness(max(n.Dot(v), 0), f0, rough)
		src := irr
		if subsurfaceWrap(lobes.Subsurface.Radius) < 0 {
			src = sh.Evaluate(n.Scale(-1))
			for i := range src {
				src[i] *= scale
			}
		}
		for i := range out {
			out[i] += (1 - f[i]) * (1 - m) * baseColor[i] * ssA * (sanitizeNonNegativeFinite(lobes.Subsurface.Color[i])*src[i] - irr[i])
		}
	}
	if sheen {
		e := sheenAlbedo(n.Dot(v), sanitizeUnit(lobes.Sheen.Roughness))
		k := 1 - sheenMax(lobes.Sheen)*e
		for i := range out {
			out[i] = out[i]*k + sanitizeNonNegativeFinite(lobes.Sheen.Color[i])*e*irr[i]
		}
	}
	return out
}

// ProbeIBLLobesWGSL declares evaluate_probe_ibl_lobes(world_pos, normal, view_dir, base_color, metallic, roughness, ao, sheen, subsurface, ss_wrap), evaluate_probe_ibl with the sheen and subsurface lobes, whose arguments follow the _lobes functions of [MaterialFeaturesWGSL]; [EvaluateProbeIBLLobes] is its CPU reference. Include it after [ProbeIBLWGSL] (or [ProbeIBLWGSLForGroup]) and [MaterialFeaturesWGSL].
const ProbeIBLLobesWGSL = `
fn evaluate_probe_ibl_lobes(world_pos: vec3<f32>, normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, ao: f32, sheen: vec4<f32>, subsurface: vec4<f32>, ss_wrap: f32) -> vec3<f32> {
	var ibl = evaluate_probe_ibl(world_pos, normal, view_dir, base_color, metallic, roughness, ao);
	let has_sheen = sheen.x > 0.0 || sheen.y > 0.0 || sheen.z > 0.0;
	if (subsurface.w <= 0.0 && !has_sheen) {
		return ibl;
	}
	let n = normalize(normal);
	let v = normalize(view_dir);
	let scale = ao * probe_ibl.params.x * 0.31830989;
	let irr = evaluate_probe_irradiance_sh(n) * scale;
	if (subsurface.w > 0.0) {
		let m = clamp(metallic, 0.0, 1.0);
		let f = probe_fresnel_schlick_roughness(max(dot(n, v), 0.0), mix(vec3<f32>(0.04), base_color, m), clamp(roughness, 0.0, 1.0));
		var src = irr;
		if (ss_wrap < 0.0) {
			src = evaluate_probe_irradiance_sh(-n) * scale;
		}
		ibl = ibl + (vec3<f32>(1.0) - f) * (1.0 - m) * base_color * subsurface.w * (subsurface.xyz * src - irr);
	}
	if (has_sheen) {
		let e = material_sheen_albedo(dot(n, v), sheen.w);
		ibl = ibl * (1.0 - max(sheen.x, max(sheen.y, sheen.z)) * e) + sheen.xyz * (e * irr);
	}
	return ibl;
}
`
