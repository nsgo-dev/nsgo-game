package render3d

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// MaterialFeatureUniformSize is the byte size of [MaterialFeatureUniform] (32 bytes, two 16-byte vec4 blocks).
const MaterialFeatureUniformSize = 32

func sanitizeUnit(v float32) float32 {
	if !finite(v) || v <= 0 {
		return 0
	}
	if v >= 1 {
		return 1
	}
	return v
}

func sanitizeAnisoStrength(v float32) float32 {
	if !finite(v) || v == 0 {
		return 0
	}
	return clampRange(v, -1, 1)
}

func sanitizeAnisoRotation(v float32) float32 {
	if !finite(v) || v == 0 {
		return 0
	}
	return v
}

func sanitizeNonNegativeFinite(v float32) float32 {
	if !finite(v) || v <= 0 {
		return 0
	}
	return v
}

// MaterialFeatureUniform holds the per-material parameters for optional rim, backlight and anisotropy shading
// bound only by feature-enabled pipeline variants so default PBR draws keep [PBRDrawUniformSize] unchanged.
type MaterialFeatureUniform struct {
	// RimAmount is the rim intensity in [0, 1].
	RimAmount float32
	// RimTint blends the rim color from white (0) to base color (1), in [0, 1].
	RimTint float32
	// AnisotropyStrength controls specular elongation in [-1, 1]; 0 is isotropic.
	AnisotropyStrength float32
	// AnisotropyRotation rotates the surface tangent in the tangent plane, in radians.
	AnisotropyRotation float32
	// BacklightColor is the linear RGB wrapped back-face diffuse color (pre-scaled by strength).
	BacklightColor math3d.Vec3
}

// Enabled reports whether any of rim, backlight or anisotropy is active on u (ignoring non-finite or non-positive values).
func (u MaterialFeatureUniform) Enabled() bool {
	return sanitizeUnit(u.RimAmount) > 0 || sanitizeAnisoStrength(u.AnisotropyStrength) != 0 ||
		sanitizeNonNegativeFinite(u.BacklightColor.X) > 0 ||
		sanitizeNonNegativeFinite(u.BacklightColor.Y) > 0 ||
		sanitizeNonNegativeFinite(u.BacklightColor.Z) > 0
}

// Encode writes u into dst as the 32-byte little-endian uniform block [MaterialFeaturesWGSL] declares
// and returns dst[:MaterialFeatureUniformSize] without allocating. Non-finite and out-of-range inputs
// are clamped or zeroed so IEEE NaN/Inf is never uploaded to the GPU. It panics if len(dst) < MaterialFeatureUniformSize.
func (u MaterialFeatureUniform) Encode(dst []byte) []byte {
	if len(dst) < MaterialFeatureUniformSize {
		panic("render3d: MaterialFeatureUniform.Encode: dst shorter than MaterialFeatureUniformSize")
	}
	dst = dst[:MaterialFeatureUniformSize]
	putVec4(dst[0:], math3d.Vec4{
		X: sanitizeUnit(u.RimAmount),
		Y: sanitizeUnit(u.RimTint),
		Z: sanitizeAnisoStrength(u.AnisotropyStrength),
		W: sanitizeAnisoRotation(u.AnisotropyRotation),
	})
	putVec4(dst[16:], math3d.Vec4{
		X: sanitizeNonNegativeFinite(u.BacklightColor.X),
		Y: sanitizeNonNegativeFinite(u.BacklightColor.Y),
		Z: sanitizeNonNegativeFinite(u.BacklightColor.Z),
	})
	return dst
}

// MaterialOpticalUniformSize is the byte size of [MaterialOpticalUniform] (64 bytes, four 16-byte vec4 blocks).
const MaterialOpticalUniformSize = 64

// MaterialOpticalUniform holds the per-material parameters for KHR_materials_volume, KHR_materials_specular, KHR_materials_iridescence, and KHR_materials_dispersion bound only by opt-in optical pipeline variants so standard PBR incurs zero extra cost.
type MaterialOpticalUniform struct {
	// ThicknessFactor is the volume thickness factor (>= 0; 0 disables volume absorption and refraction offset).
	ThicknessFactor float32
	// AttenuationDistance is the Beer-Lambert attenuation distance in world units (0 or +Inf = infinite, no distance absorption).
	AttenuationDistance float32
	// AttenuationColor is the linear RGB Beer-Lambert color at AttenuationDistance, each channel in [0, 1].
	AttenuationColor math3d.Vec3
	// IOR is the dielectric index of refraction (>= 1.0; 0 defaults to DefaultMaterialIOR = 1.5).
	IOR float32
	// Dispersion is the KHR_materials_dispersion strength (20 / Abbe number, >= 0; 0 disables 3-tap RGB dispersion).
	Dispersion float32
	// SpecularFactor is the KHR_materials_specular dielectric modulation in [0, 1] (default 1.0).
	SpecularFactor float32
	// SpecularColorFactor is the KHR_materials_specular linear RGB tint (each channel >= 0; default 1, 1, 1).
	SpecularColorFactor math3d.Vec3
	// IridescenceFactor is the KHR_materials_iridescence blend weight in [0, 1].
	IridescenceFactor float32
	// IridescenceIOR is the thin-film IOR (>= 1.0; 0 defaults to DefaultIridescenceIOR = 1.3).
	IridescenceIOR float32
	// IridescenceThicknessMin is the thin-film thickness in nanometers a thickness texel of 0 picks (>= 0; above IridescenceThicknessMax inverts the mapping).
	IridescenceThicknessMin float32
	// IridescenceThicknessMax is the thin-film thickness in nanometers a thickness texel of 1 picks (>= 0).
	IridescenceThicknessMax float32
}

// DefaultMaterialOpticalUniform returns a [MaterialOpticalUniform] with neutral glTF 2.0 defaults (no volume absorption, specular factor 1 with white tint, iridescence off, dispersion 0, IOR 1.5).
func DefaultMaterialOpticalUniform() MaterialOpticalUniform {
	return MaterialOpticalUniform{
		AttenuationDistance:     float32(math.Inf(1)),
		AttenuationColor:        math3d.Vec3{X: 1, Y: 1, Z: 1},
		IOR:                     DefaultMaterialIOR,
		SpecularFactor:          1,
		SpecularColorFactor:     math3d.Vec3{X: 1, Y: 1, Z: 1},
		IridescenceIOR:          DefaultIridescenceIOR,
		IridescenceThicknessMin: DefaultIridescenceThicknessMin,
		IridescenceThicknessMax: DefaultIridescenceThicknessMax,
	}
}

// OpticalUniform builds a [MaterialOpticalUniform] from m's [MaterialFeatures] and m.EffectiveIOR().
func (m Material) OpticalUniform() MaterialOpticalUniform {
	u := DefaultMaterialOpticalUniform()
	u.IOR = m.EffectiveIOR()
	if v := m.Features.Volume; v != nil {
		u.ThicknessFactor = v.ThicknessFactor
		u.AttenuationDistance = v.AttenuationDistance
		u.AttenuationColor = math3d.Vec3{X: v.AttenuationColor[0], Y: v.AttenuationColor[1], Z: v.AttenuationColor[2]}
		u.IOR = v.EffectiveIOR(u.IOR)
	}
	if s := m.Features.Specular; s != nil {
		u.SpecularFactor = s.SpecularFactor
		u.SpecularColorFactor = math3d.Vec3{X: s.SpecularColorFactor[0], Y: s.SpecularColorFactor[1], Z: s.SpecularColorFactor[2]}
	}
	if ir := m.Features.Iridescence; ir != nil {
		u.IridescenceFactor = ir.IridescenceFactor
		u.IridescenceIOR = ir.EffectiveIOR()
		u.IridescenceThicknessMin, u.IridescenceThicknessMax = ir.EffectiveThicknessRange()
	}
	if d := m.Features.Dispersion; d != nil {
		u.Dispersion = d.Dispersion
	}
	return u
}

// Enabled reports whether u activates any non-default optical behavior (volume thickness, non-default dielectric specular, iridescence, or chromatic dispersion).
func (u MaterialOpticalUniform) Enabled() bool {
	if sanitizeNonNegativeFinite(u.ThicknessFactor) > 0 || sanitizeNonNegativeFinite(u.Dispersion) > 0 || sanitizeUnit(u.IridescenceFactor) > 0 {
		return true
	}
	sf := sanitizeUnit(u.SpecularFactor)
	if sf != 1 {
		return true
	}
	return sanitizeNonNegativeFinite(u.SpecularColorFactor.X) != 1 ||
		sanitizeNonNegativeFinite(u.SpecularColorFactor.Y) != 1 ||
		sanitizeNonNegativeFinite(u.SpecularColorFactor.Z) != 1
}

// Encode writes u into dst as the 64-byte little-endian uniform block declared by [OpticalBRDFWGSL] and returns dst[:MaterialOpticalUniformSize] without allocating. Non-finite and out-of-range inputs are sanitized so IEEE NaN/Inf is never uploaded to the GPU. It panics if len(dst) < MaterialOpticalUniformSize.
func (u MaterialOpticalUniform) Encode(dst []byte) []byte {
	if len(dst) < MaterialOpticalUniformSize {
		panic("render3d: MaterialOpticalUniform.Encode: dst shorter than MaterialOpticalUniformSize")
	}
	dst = dst[:MaterialOpticalUniformSize]

	thickness := sanitizeNonNegativeFinite(u.ThicknessFactor)
	var invAttenDist float32
	if finite(u.AttenuationDistance) && u.AttenuationDistance > 0 {
		inv := float32(1.0 / float64(u.AttenuationDistance))
		if finite(inv) && inv > 0 {
			invAttenDist = inv
		}
	}
	ior := u.IOR
	if !finite(ior) || ior <= 0 {
		ior = DefaultMaterialIOR
	} else if ior < 1 {
		ior = 1
	}
	dispersion := sanitizeNonNegativeFinite(u.Dispersion)

	attenColor := math3d.Vec3{
		X: sanitizeUnit(u.AttenuationColor.X),
		Y: sanitizeUnit(u.AttenuationColor.Y),
		Z: sanitizeUnit(u.AttenuationColor.Z),
	}
	if invAttenDist == 0 {
		attenColor = math3d.Vec3{X: 1, Y: 1, Z: 1}
	}
	specFactor := sanitizeUnit(u.SpecularFactor)
	specColor := math3d.Vec3{
		X: sanitizeNonNegativeFinite(u.SpecularColorFactor.X),
		Y: sanitizeNonNegativeFinite(u.SpecularColorFactor.Y),
		Z: sanitizeNonNegativeFinite(u.SpecularColorFactor.Z),
	}
	iridFactor := sanitizeUnit(u.IridescenceFactor)
	iridIOR := u.IridescenceIOR
	if !finite(iridIOR) || iridIOR <= 0 {
		iridIOR = DefaultIridescenceIOR
	} else if iridIOR < 1 {
		iridIOR = 1
	}
	iridMin := sanitizeNonNegativeFinite(u.IridescenceThicknessMin)
	iridMax := sanitizeNonNegativeFinite(u.IridescenceThicknessMax)
	if iridMin == 0 && iridMax == 0 {
		iridMin = DefaultIridescenceThicknessMin
		iridMax = DefaultIridescenceThicknessMax
	}

	// vec4 volume_params: thickness_factor, inv_attenuation_distance, ior, dispersion
	putVec4(dst[0:], math3d.Vec4{X: thickness, Y: invAttenDist, Z: ior, W: dispersion})
	// vec4 attenuation_specular: attenuation_color.rgb, specular_factor
	putVec4(dst[16:], math3d.Vec4{X: attenColor.X, Y: attenColor.Y, Z: attenColor.Z, W: specFactor})
	// vec4 specular_iridescence: specular_color.rgb, iridescence_factor
	putVec4(dst[32:], math3d.Vec4{X: specColor.X, Y: specColor.Y, Z: specColor.Z, W: iridFactor})
	// vec4 iridescence_params: iridescence_ior, thickness_min_nm, thickness_max_nm, reserved
	putVec4(dst[48:], math3d.Vec4{X: iridIOR, Y: iridMin, Z: iridMax, W: 0})
	return dst
}

// FallbackTangent projects world +X onto the plane perpendicular to unit normal n, falling back to world +Z
// when n is nearly parallel to +X. It matches material_fallback_tangent in [MaterialFeaturesWGSL].
func FallbackTangent(n math3d.Vec3) math3d.Vec3 {
	ref := math3d.Vec3{X: 1}
	if n.X > 0.99 || n.X < -0.99 {
		ref = math3d.Vec3{Z: 1}
	}
	return ref.Sub(n.Scale(n.Dot(ref))).Norm()
}

// AnisotropyTangent orthonormalizes tangent against unit normal n (falling back to [FallbackTangent] when tangent
// is zero or parallel to n) and rotates it in the tangent plane by rotation radians. It matches
// material_rotate_tangent / material_tangent_frame in [MaterialFeaturesWGSL].
func AnisotropyTangent(n, tangent math3d.Vec3, rotation float32) math3d.Vec3 {
	t := FallbackTangent(n)
	if tangent.LenSq() > 1e-10 {
		ortho := tangent.Sub(n.Scale(n.Dot(tangent)))
		if ortho.LenSq() > 1e-10 {
			t = ortho.Norm()
		}
	}
	rot := sanitizeAnisoRotation(rotation)
	if rot != 0 {
		b := n.Cross(t)
		c := float32(math.Cos(float64(rot)))
		s := float32(math.Sin(float64(rot)))
		t = t.Scale(c).Add(b.Scale(s)).Norm()
	}
	return t
}

// Alphas returns the GGX tangent and bitangent roughness used for directional highlights.
func (a AnisotropyFeature) Alphas(roughness float32) (float32, float32) {
	return anisotropyAlphas(roughness, a.Strength)
}

func anisotropyAlphas(roughness, strength float32) (at, ab float32) {
	r := clampRange(roughness, minPerceptualRoughness, 1)
	a := r * r
	s := sanitizeAnisoStrength(strength)
	k := s
	if k < 0 {
		k = -k
	}
	aniso := a + (1-a)*(k*k)
	if s >= 0 {
		return aniso, a
	}
	return a, aniso
}

// MaterialFeaturesWGSL declares [MaterialFeatureUniform], tangent-frame derivation from screen-space derivatives
// or vertex tangents with world +X fallback and tangent-plane rotation, and the feature-aware PBR BRDF and light-rig
// shading functions (rim lighting, thin-surface backlight, and KHR_materials_anisotropy GGX), composing with ambient
// occlusion (SSAO and occlusion maps), the 2x2 spot shadow atlas, and spot projector cookies. Include it after
// [LightWGSL] only in pipeline variants that enable these features.
//
// It also declares MaterialLobeUniform ([MaterialLobeUniform]) and the _lobes variants pbr_brdf_features_lobes and shade_pbr_features_lobes_layered_spots_ao, which take three more arguments: sheen (linear color, roughness) as [SheenFeature], subsurface (linear color, amount) as [SubsurfaceFeature], and ss_wrap, the value material_subsurface_wrap_curved(radius, curvature) returns ([SubsurfaceWrap]; -1 for a thin surface), or material_subsurface_wrap(radius) where the curvature is unknown. The functions without the suffix call them with sheen and subsurface off and shade exactly as before. The clustered _lobes functions shade area lights with both lobes through area_light_radiance_lobes; image-based light takes them through evaluate_probe_ibl_lobes in [ProbeIBLLobesWGSL].
const MaterialFeaturesWGSL = MaterialBRDFWGSL + materialFeatureLightsWGSL

// MaterialBRDFWGSL contains the binding-independent surface lobes shared by raster and camera lighting.
const MaterialBRDFWGSL = `
struct MaterialFeatureUniform {
	rim_aniso: vec4<f32>,
	backlight: vec4<f32>,
}

struct MaterialLobeUniform {
	sheen: vec4<f32>,
	subsurface: vec4<f32>,
	subsurface_radius: vec4<f32>,
}

fn material_sheen_charlie(ndoth: f32, ndotv: f32, ndotl: f32, roughness: f32) -> f32 {
	let r = clamp(roughness, 0.07, 1.0);
	let inv_a = 1.0 / (r * r);
	let sin2h = max(1.0 - ndoth * ndoth, 1e-7);
	let d = (2.0 + inv_a) * pow(sin2h, 0.5 * inv_a) / (2.0 * 3.14159265);
	let vis = 1.0 / max(4.0 * (ndotl + ndotv - ndotl * ndotv), 1e-4);
	return d * vis;
}

fn material_sheen_albedo(ndotv: f32, roughness: f32) -> f32 {
	let r = clamp(roughness, 0.07, 1.0);
	let nv = clamp(ndotv, 0.0, 1.0);
	let r2 = r * r;
	var a = -8.48 * r2 + 14.3 * r - 9.95;
	var b = 1.97 * r2 - 3.27 * r + 0.72;
	var c = 0.1 * (r - 0.25);
	if (r < 0.25) {
		a = -339.2 * r2 + 161.4 * r - 25.9;
		b = 44.0 * r2 - 23.7 * r + 3.26;
		c = 0.0;
	}
	return clamp((exp(a * nv + b) + c) / 3.14159265, 0.0, 1.0);
}

fn material_subsurface_wrap_curved(radius: f32, curvature: f32) -> f32 {
	if (radius > 0.0) {
		if (curvature < 0.0) {
			return 0.5;
		}
		return min(radius * curvature, 1.0);
	}
	return -1.0;
}

fn material_subsurface_wrap(radius: f32) -> f32 {
	return material_subsurface_wrap_curved(radius, -1.0);
}

fn material_subsurface_term(ndotl: f32, wrap: f32) -> f32 {
	if (wrap < 0.0) {
		return max(-ndotl, 0.0);
	}
	return max(ndotl + wrap, 0.0) / ((1.0 + wrap) * (1.0 + wrap));
}

fn material_extra_diffuse(ndotl: f32, back: vec3<f32>, ss_color: vec3<f32>, ss_wrap: f32) -> vec3<f32> {
	return back * max(-ndotl, 0.0) + ss_color * material_subsurface_term(ndotl, ss_wrap);
}

fn material_fallback_tangent(n: vec3<f32>) -> vec3<f32> {
	var ref_axis = vec3<f32>(1.0, 0.0, 0.0);
	if (abs(n.x) > 0.99) {
		ref_axis = vec3<f32>(0.0, 0.0, 1.0);
	}
	return normalize(ref_axis - n * dot(n, ref_axis));
}

fn material_rotate_tangent(n: vec3<f32>, tangent: vec3<f32>, rotation: f32) -> vec3<f32> {
	var t = material_fallback_tangent(n);
	let t_ortho = tangent - n * dot(n, tangent);
	if (dot(t_ortho, t_ortho) > 1e-10) {
		t = normalize(t_ortho);
	}
	if (rotation != 0.0) {
		let b = cross(n, t);
		let c = cos(rotation);
		let s = sin(rotation);
		t = normalize(t * c + b * s);
	}
	return t;
}

fn material_tangent_frame(n: vec3<f32>, dp1: vec3<f32>, dp2: vec3<f32>, duv1: vec2<f32>, duv2: vec2<f32>, rotation: f32) -> vec3<f32> {
	var t = material_fallback_tangent(n);
	let det = duv1.x * duv2.y - duv1.y * duv2.x;
	if (abs(det) > 1e-10) {
		let inv_det = 1.0 / det;
		let t_raw = (dp1 * duv2.y - dp2 * duv1.y) * inv_det;
		let t_ortho = t_raw - n * dot(n, t_raw);
		if (dot(t_ortho, t_ortho) > 1e-10) {
			t = normalize(t_ortho);
		}
	}
	if (rotation != 0.0) {
		let b = cross(n, t);
		let c = cos(rotation);
		let s = sin(rotation);
		t = normalize(t * c + b * s);
	}
	return t;
}

fn pbr_brdf_optical(
	n: vec3<f32>,
	t_vec: vec3<f32>,
	v: vec3<f32>,
	l: vec3<f32>,
	base_color: vec3<f32>,
	metallic: f32,
	roughness: f32,
	rim_amount: f32,
	rim_tint: f32,
	aniso_strength: f32,
	sheen: vec4<f32>,
	ss_amount: f32,
 dielectric_f0: f32,
 transmission: f32,
) -> vec3<f32> {
	let ndotl = dot(n, l);
	if (ndotl <= 0.0) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	// A normal facing away from v shades with dot(n, v) clamped, as pbr_brdf does.
	let ndotv_raw = dot(n, v);
	let ndotv = max(ndotv_raw, 1e-4);
	let m = clamp(metallic, 0.0, 1.0);
	let r = clamp(roughness, 0.045, 1.0);
	let a = r * r;
	let pi = 3.14159265;
	let f0 = mix(vec3<f32>(dielectric_f0), base_color, m);

	var rim = vec3<f32>(0.0, 0.0, 0.0);
	if (rim_amount > 0.0) {
		let rim_a = clamp(rim_amount, 0.0, 1.0);
		let rim_tc = clamp(rim_tint, 0.0, 1.0);
		let rim_t = clamp(1.0 - clamp(ndotv_raw, 0.0, 1.0), 0.0, 1.0);
		let rim_fresnel = rim_t * rim_t * rim_t;
		let rim_color = mix(vec3<f32>(1.0, 1.0, 1.0), base_color, rim_tc);
		rim = rim_color * (rim_a * rim_fresnel / pi);
	}

	let h_raw = v + l;
	let h_len2 = dot(h_raw, h_raw);
	if (h_len2 <= 1e-8) {
		return (vec3<f32>(1.0, 1.0, 1.0) - f0) * (1.0 - m) * (1.0 - transmission) * base_color / pi + rim;
	}
	let h = h_raw / sqrt(h_len2);
	let ndoth = max(dot(n, h), 0.0);
	let vdoth = max(dot(v, h), 0.0);

	var d: f32;
	var vis: f32;
	let s = clamp(aniso_strength, -1.0, 1.0);
	if (abs(s) > 0.0) {
		let k = abs(s);
		let aniso_a = mix(a, 1.0, k * k);
		var at = a;
		var ab = a;
		if (s >= 0.0) {
			at = aniso_a;
		} else {
			ab = aniso_a;
		}
		let b_vec = cross(n, t_vec);
		let tdoth = dot(t_vec, h);
		let bdoth = dot(b_vec, h);
		let a2 = at * ab;
		let f_vec = vec3<f32>(ab * tdoth, at * bdoth, a2 * ndoth);
		let w2 = a2 / max(dot(f_vec, f_vec), 1e-12);
		d = a2 * w2 * w2 / pi;

		let tdotv = dot(t_vec, v);
		let bdotv = dot(b_vec, v);
		let tdotl = dot(t_vec, l);
		let bdotl = dot(b_vec, l);
		let gv = ndotl * length(vec3<f32>(at * tdotv, ab * bdotv, ndotv));
		let gl = ndotv * length(vec3<f32>(at * tdotl, ab * bdotl, ndotl));
		vis = 0.5 / max(gv + gl, 1e-6);
	} else {
		let a2 = a * a;
		let denom = ndoth * ndoth * (a2 - 1.0) + 1.0;
		d = a2 / (pi * denom * denom);
		let gv = ndotl * sqrt(ndotv * ndotv * (1.0 - a2) + a2);
		let gl = ndotv * sqrt(ndotl * ndotl * (1.0 - a2) + a2);
		vis = 0.5 / max(gv + gl, 1e-6);
	}

	let t = clamp(1.0 - vdoth, 0.0, 1.0);
	let t2 = t * t;
	let f = f0 + (vec3<f32>(1.0, 1.0, 1.0) - f0) * (t2 * t2 * t);

	let spec = d * vis * f * (1.0 - light_specular_cut);
	var diff = (vec3<f32>(1.0, 1.0, 1.0) - f) * (1.0 - m) * (1.0 - transmission) * base_color / pi;
	if (ss_amount > 0.0) {
		diff = diff * (1.0 - ss_amount);
	}
	var layered = diff + spec;
	if (sheen.x > 0.0 || sheen.y > 0.0 || sheen.z > 0.0) {
		let sheen_max = max(sheen.x, max(sheen.y, sheen.z));
		let scale = 1.0 - sheen_max * max(material_sheen_albedo(ndotv, sheen.w), material_sheen_albedo(ndotl, sheen.w));
		layered = layered * scale + sheen.xyz * material_sheen_charlie(ndoth, ndotv, ndotl, sheen.w);
	}
	return layered + rim;
}

fn pbr_brdf_features_lobes(
	n: vec3<f32>,
	t_vec: vec3<f32>,
	v: vec3<f32>,
	l: vec3<f32>,
	base_color: vec3<f32>,
	metallic: f32,
	roughness: f32,
	rim_amount: f32,
	rim_tint: f32,
	aniso_strength: f32,
	sheen: vec4<f32>,
	ss_amount: f32,
) -> vec3<f32> {
 return pbr_brdf_optical(n,t_vec,v,l,base_color,metallic,roughness,rim_amount,rim_tint,aniso_strength,sheen,ss_amount,0.04,0.0);
}

fn pbr_brdf_features(
	n: vec3<f32>,
	t_vec: vec3<f32>,
	v: vec3<f32>,
	l: vec3<f32>,
	base_color: vec3<f32>,
	metallic: f32,
	roughness: f32,
	rim_amount: f32,
	rim_tint: f32,
	aniso_strength: f32,
) -> vec3<f32> {
	return pbr_brdf_features_lobes(n, t_vec, v, l, base_color, metallic, roughness, rim_amount, rim_tint, aniso_strength, vec4<f32>(0.0, 0.0, 0.0, 0.0), 0.0);
}
`

const materialFeatureLightsWGSL = `fn shade_pbr_features_lobes_layered_shadows_ao(
	world_pos: vec3<f32>,
	normal: vec3<f32>,
	tangent: vec3<f32>,
	view_dir: vec3<f32>,
	base_color: vec3<f32>,
	metallic: f32,
	roughness: f32,
	shadow_vis: vec3<f32>,
	point_vis: vec4<f32>,
	spot_vis: vec4<f32>,
	draw_layer: u32,
	ao: f32,
	rim_aniso: vec4<f32>,
	backlight_color: vec3<f32>,
	sheen: vec4<f32>,
	subsurface: vec4<f32>,
	ss_wrap: f32,
) -> vec3<f32> {
	let n = normalize(normal);
	let v = normalize(view_dir);
	let pi = 3.14159265;
	let has_backlight = backlight_color.x > 0.0 || backlight_color.y > 0.0 || backlight_color.z > 0.0;
	let inv_pi_backlight = backlight_color / pi;
	let has_ss = subsurface.w > 0.0;
	let ss_color = subsurface.w * (1.0 - clamp(metallic, 0.0, 1.0)) * base_color * subsurface.xyz / pi;
	let has_extra = has_backlight || has_ss;
	var amb_base = base_color;
	if (has_ss) {
		amb_base = base_color * (vec3<f32>(1.0 - subsurface.w) + subsurface.w * subsurface.xyz);
	}
	let amb_fill = lights.ambient.xyz + hemisphere_fill(n);
	var lo = amb_fill * amb_base * ao;
	if (sheen.x > 0.0 || sheen.y > 0.0 || sheen.z > 0.0) {
		let e = material_sheen_albedo(dot(n, v), sheen.w);
		lo = lo * (1.0 - max(sheen.x, max(sheen.y, sheen.z)) * e) + amb_fill * sheen.xyz * (e * ao);
	}
	let dir_count = lights.counts.x;
	for (var di: u32 = 0u; di < 4u; di = di + 1u) {
		if (di >= dir_count) {
			break;
		}
		if (!light_mask_matches(light_mask_u32(lights.dir_masks, di), draw_layer)) {
			continue;
		}
		let dl = lights.directional[di];
		light_specular_cut = light_specular_cut_at(di);
		let l = dl.to_light.xyz;
		let ndotl_raw = dot(n, l);
		var vis = vec3<f32>(1.0, 1.0, 1.0);
		if (di == 0u) {
			vis = shadow_vis;
		}
		if (ndotl_raw > 0.0) {
			lo = lo + pbr_brdf_features_lobes(n, tangent, v, l, base_color, metallic, roughness, rim_aniso.x, rim_aniso.y, rim_aniso.z, sheen, subsurface.w) * (dl.color.xyz * vis * ndotl_raw);
		}
		if (has_extra) {
			lo = lo + material_extra_diffuse(ndotl_raw, inv_pi_backlight, ss_color, ss_wrap) * (dl.color.xyz * vis);
		}
	}
	let pt_count = lights.counts.y;
	for (var pi_idx: u32 = 0u; pi_idx < 16u; pi_idx = pi_idx + 1u) {
		if (pi_idx >= pt_count) {
			break;
		}
		let pt_mask = light_mask_u32(lights.point_masks[pi_idx / 4u], pi_idx % 4u);
		if (!light_mask_matches(pt_mask, draw_layer)) {
			continue;
		}
		let pl = lights.point[pi_idx];
		light_specular_cut = light_specular_cut_at(4u + pi_idx);
		let to_light = pl.position_range.xyz - world_pos;
		let dist_sq = dot(to_light, to_light);
		let atten = point_light_attenuation(dist_sq, pl.position_range.w);
		if (atten > 0.0 && dist_sq > 1e-12) {
			let l = to_light / sqrt(dist_sq);
			let ndotl_raw = dot(n, l);
			let pvis = point_vis_for_tile(point_vis, point_shadow_tile_for_slot(pi_idx));
			var pt_color = pl.color.xyz;
			if ((ndotl_raw > 0.0 || has_extra) && lights.point_cookie_uv[pi_idx].z > 0.0) {
				pt_color = pt_color * sample_point_cookie(-l, lights.point_cookie_inv_rot[pi_idx], lights.point_cookie_uv[pi_idx]);
			}
			if (ndotl_raw > 0.0) {
				lo = lo + pbr_brdf_features_lobes(n, tangent, v, l, base_color, metallic, roughness, rim_aniso.x, rim_aniso.y, rim_aniso.z, sheen, subsurface.w) * (pt_color * atten * ndotl_raw * pvis);
			}
			if (has_extra) {
				lo = lo + material_extra_diffuse(ndotl_raw, inv_pi_backlight, ss_color, ss_wrap) * (pt_color * atten * pvis);
			}
		}
	}
	let spot_count = lights.counts.z;
	for (var si: u32 = 0u; si < 8u; si = si + 1u) {
		if (si >= spot_count) {
			break;
		}
		let spot_mask = light_mask_u32(lights.spot_masks[si / 4u], si % 4u);
		if (!light_mask_matches(spot_mask, draw_layer)) {
			continue;
		}
		let sl = lights.spot[si];
		light_specular_cut = light_specular_cut_at(20u + si);
		let to_light = sl.position_range.xyz - world_pos;
		let dist_sq = dot(to_light, to_light);
		if (dist_sq > 1e-12) {
			let l = to_light / sqrt(dist_sq);
			let atten = point_light_attenuation(dist_sq, sl.position_range.w) * spot_cone_attenuation(sl.direction_scale.xyz, l, sl.direction_scale.w, sl.color_offset.w);
			let ndotl_raw = dot(n, l);
			let svis = spot_vis_for_tile(spot_vis, spot_shadow_tile_for_slot(si));
			if (atten > 0.0 && (ndotl_raw > 0.0 || has_extra)) {
				let cookie = sample_spot_cookie(world_pos, lights.spot_cookie_vp[si], lights.spot_cookie_uv[si]);
				if (ndotl_raw > 0.0) {
					lo = lo + pbr_brdf_features_lobes(n, tangent, v, l, base_color, metallic, roughness, rim_aniso.x, rim_aniso.y, rim_aniso.z, sheen, subsurface.w) * (sl.color_offset.xyz * cookie * (atten * ndotl_raw * svis));
				}
				if (has_extra) {
					lo = lo + material_extra_diffuse(ndotl_raw, inv_pi_backlight, ss_color, ss_wrap) * (sl.color_offset.xyz * cookie * (atten * svis));
				}
			}
		}
	}
	return lo;
}

fn shade_pbr_features_lobes_layered_spots_ao(
	world_pos: vec3<f32>,
	normal: vec3<f32>,
	tangent: vec3<f32>,
	view_dir: vec3<f32>,
	base_color: vec3<f32>,
	metallic: f32,
	roughness: f32,
	shadow_vis: f32,
	point0_vis: f32,
	spot_vis: vec4<f32>,
	draw_layer: u32,
	ao: f32,
	rim_aniso: vec4<f32>,
	backlight_color: vec3<f32>,
	sheen: vec4<f32>,
	subsurface: vec4<f32>,
	ss_wrap: f32,
) -> vec3<f32> {
	return shade_pbr_features_lobes_layered_shadows_ao(world_pos, normal, tangent, view_dir, base_color, metallic, roughness, vec3<f32>(shadow_vis), vec4<f32>(point0_vis, 1.0, 1.0, 1.0), spot_vis, draw_layer, ao, rim_aniso, backlight_color, sheen, subsurface, ss_wrap);
}

fn shade_pbr_features_layered_spots_ao(
	world_pos: vec3<f32>,
	normal: vec3<f32>,
	tangent: vec3<f32>,
	view_dir: vec3<f32>,
	base_color: vec3<f32>,
	metallic: f32,
	roughness: f32,
	shadow_vis: f32,
	point0_vis: f32,
	spot_vis: vec4<f32>,
	draw_layer: u32,
	ao: f32,
	rim_aniso: vec4<f32>,
	backlight_color: vec3<f32>,
) -> vec3<f32> {
	return shade_pbr_features_lobes_layered_spots_ao(world_pos, normal, tangent, view_dir, base_color, metallic, roughness, shadow_vis, point0_vis, spot_vis, draw_layer, ao, rim_aniso, backlight_color, vec4<f32>(0.0, 0.0, 0.0, 0.0), vec4<f32>(0.0, 0.0, 0.0, 0.0), 0.0);
}

fn shade_pbr_features_layered(
	world_pos: vec3<f32>,
	normal: vec3<f32>,
	tangent: vec3<f32>,
	view_dir: vec3<f32>,
	base_color: vec3<f32>,
	metallic: f32,
	roughness: f32,
	shadow_vis: f32,
	point0_vis: f32,
	spot0_vis: f32,
	draw_layer: u32,
	rim_aniso: vec4<f32>,
	backlight_color: vec3<f32>,
) -> vec3<f32> {
	return shade_pbr_features_layered_spots_ao(world_pos, normal, tangent, view_dir, base_color, metallic, roughness, shadow_vis, point0_vis, vec4<f32>(spot0_vis, 1.0, 1.0, 1.0), draw_layer, 1.0, rim_aniso, backlight_color);
}
`

const clusterLightRadianceFeaturesWGSL = `
fn area_light_radiance_lobes(light: ClusterLightGPU, world_pos: vec3<f32>, n: vec3<f32>, v: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, sheen: vec4<f32>, subsurface: vec4<f32>, ss_wrap: f32) -> vec3<f32> {
	let has_sheen = sheen.x > 0.0 || sheen.y > 0.0 || sheen.z > 0.0;
	if (subsurface.w <= 0.0 && !has_sheen) {
		return area_light_radiance(light, world_pos, n, v, base_color, metallic, roughness);
	}
	let m = clamp(metallic, 0.0, 1.0);
	var lo = area_light_radiance(light, world_pos, n, v, base_color * (1.0 - subsurface.w * (1.0 - m)), metallic, roughness);
	let ndotv_raw = dot(n, v);
	let half_w = light.spot_params.w;
	let half_h = bitcast<f32>(light.mask_pad.y);
	if (half_w <= 0.0 || half_h <= 0.0) {
		return lo;
	}
	let shape = light.mask_pad.w & 7u;
	let two_sided = (light.mask_pad.w & 8u) != 0u;
	let light_n = light.dir_kind.xyz;
	let right = light.spot_params.xyz;
	let rel = world_pos - light.pos_range.xyz;
	var d_plane = dot(rel, light_n);
	let dist_sq = dot(rel, rel);
	if (dist_sq <= 1e-12) {
		return lo;
	}
	if (shape <= 1u) {
		if (d_plane <= 0.0) {
			if (!two_sided) {
				return lo;
			}
			d_plane = -d_plane;
		}
	}
	let up = cross(right, light_n);
	let closest = length(right * clamp(dot(rel, right), -half_w, half_w) + up * clamp(dot(rel, up), -half_h, half_h) - rel);
	var window = 1.0;
	if (light.pos_range.w > 0.0) {
		let ratio = closest / light.pos_range.w;
		let ratio2 = ratio * ratio;
		let w = clamp(1.0 - ratio2 * ratio2, 0.0, 1.0);
		window = w * w;
	}
	if (window <= 0.0) {
		return lo;
	}
	let dist = sqrt(dist_sq);
	let lc = -rel / dist;
	let area = 4.0 * half_w * half_h;
	var cos_emit = d_plane / dist;
	if (shape >= 2u) {
		cos_emit = 1.0;
	}
	let omega = min(area * cos_emit / max(dist_sq, 1e-4), 6.2831853);
	let irr = light.color_intensity.rgb * (light.color_intensity.w / area * window * omega);
	let ndotl = dot(n, lc);
	var extra = vec3<f32>(0.0, 0.0, 0.0);
	if (has_sheen) {
		let ndotv = max(ndotv_raw, 1e-4);
		var e = material_sheen_albedo(ndotv, sheen.w);
		if (ndotl > 0.0) {
			e = max(e, material_sheen_albedo(ndotl, sheen.w));
		}
		lo = lo * (1.0 - max(sheen.x, max(sheen.y, sheen.z)) * e);
		let h_raw = v + lc;
		if (ndotl > 0.0 && dot(h_raw, h_raw) > 1e-8) {
			extra = sheen.xyz * (material_sheen_charlie(max(dot(n, normalize(h_raw)), 0.0), ndotv, ndotl, sheen.w) * ndotl);
		}
	}
	if (subsurface.w > 0.0) {
		extra = extra + base_color * subsurface.xyz * (subsurface.w * (1.0 - m) / 3.14159265 * material_subsurface_term(ndotl, ss_wrap));
	}
	return lo + extra * irr;
}

fn cluster_light_radiance_features_lobes_shadows(
	light: ClusterLightGPU,
	world_pos: vec3<f32>,
	n: vec3<f32>,
	t_vec: vec3<f32>,
	v: vec3<f32>,
	base_color: vec3<f32>,
	metallic: f32,
	roughness: f32,
	draw_layer: u32,
	point_vis: vec4<f32>,
	spot_vis: vec4<f32>,
	rim_aniso: vec4<f32>,
	backlight_color: vec3<f32>,
	sheen: vec4<f32>,
	subsurface: vec4<f32>,
	ss_wrap: f32,
) -> vec3<f32> {
	if (!light_mask_matches(light.mask_pad.x, draw_layer)) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let intensity = light.color_intensity.w;
	if (light.pos_range.w <= 0.0 || intensity <= 0.0) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	light_specular_cut = f32(light.mask_pad.w >> 16u) / 65535.0;
	if (light.dir_kind.w > 1.5) {
		return area_light_radiance_lobes(light, world_pos, n, v, base_color, metallic, roughness, sheen, subsurface, ss_wrap) * cluster_light_shadow_vis(light, spot_vis);
	}
	let to_light = light.pos_range.xyz - world_pos;
	let dist_sq = dot(to_light, to_light);
	if (dist_sq <= 1e-12) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let l = to_light / sqrt(dist_sq);
	var atten = point_light_attenuation(dist_sq, light.pos_range.w);
	var svis: f32 = 1.0;
	var cookie = vec3<f32>(1.0, 1.0, 1.0);
	if (light.dir_kind.w > 0.5) {
		atten = atten * spot_cone_attenuation(light.dir_kind.xyz, l, light.spot_params.x, light.spot_params.y);
		if (light.mask_pad.y > 0u && light.mask_pad.y <= 4u) {
			svis = spot_vis_for_tile(spot_vis, i32(light.mask_pad.y - 1u));
		}
		if (atten > 0.0) {
			cookie = sample_spot_cookie(world_pos, light.cookie_view_proj, light.cookie_uv_rect);
		}
	} else {
		if (light.mask_pad.y > 0u && light.mask_pad.y <= 4u) {
			svis = point_vis_for_tile(point_vis, i32(light.mask_pad.y - 1u));
		}
		if (atten > 0.0 && light.cookie_uv_rect.z > 0.0) {
			cookie = sample_point_cookie(-l, light.cookie_view_proj[0], light.cookie_uv_rect);
		}
	}
	if (atten <= 0.0) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let ndotl_raw = dot(n, l);
	let radiance = light.color_intensity.rgb * cookie * (intensity * atten * svis);
	let pi = 3.14159265;
	var lo = material_extra_diffuse(ndotl_raw, backlight_color / pi, subsurface.w * (1.0 - clamp(metallic, 0.0, 1.0)) * base_color * subsurface.xyz / pi, ss_wrap) * radiance;
	if (ndotl_raw > 0.0) {
		lo = lo + pbr_brdf_features_lobes(n, t_vec, v, l, base_color, metallic, roughness, rim_aniso.x, rim_aniso.y, rim_aniso.z, sheen, subsurface.w) * (radiance * ndotl_raw);
	}
	return lo;
}

fn cluster_light_radiance_features_lobes_shadowed(
	light: ClusterLightGPU,
	world_pos: vec3<f32>,
	n: vec3<f32>,
	t_vec: vec3<f32>,
	v: vec3<f32>,
	base_color: vec3<f32>,
	metallic: f32,
	roughness: f32,
	draw_layer: u32,
	spot_vis: vec4<f32>,
	rim_aniso: vec4<f32>,
	backlight_color: vec3<f32>,
	sheen: vec4<f32>,
	subsurface: vec4<f32>,
	ss_wrap: f32,
) -> vec3<f32> {
	return cluster_light_radiance_features_lobes_shadows(light, world_pos, n, t_vec, v, base_color, metallic, roughness, draw_layer, vec4<f32>(1.0, 1.0, 1.0, 1.0), spot_vis, rim_aniso, backlight_color, sheen, subsurface, ss_wrap);
}

fn cluster_light_radiance_features_shadowed(
	light: ClusterLightGPU,
	world_pos: vec3<f32>,
	n: vec3<f32>,
	t_vec: vec3<f32>,
	v: vec3<f32>,
	base_color: vec3<f32>,
	metallic: f32,
	roughness: f32,
	draw_layer: u32,
	spot_vis: vec4<f32>,
	rim_aniso: vec4<f32>,
	backlight_color: vec3<f32>,
) -> vec3<f32> {
	return cluster_light_radiance_features_lobes_shadowed(light, world_pos, n, t_vec, v, base_color, metallic, roughness, draw_layer, spot_vis, rim_aniso, backlight_color, vec4<f32>(0.0, 0.0, 0.0, 0.0), vec4<f32>(0.0, 0.0, 0.0, 0.0), 0.0);
}

fn cluster_light_radiance_features(
	light: ClusterLightGPU,
	world_pos: vec3<f32>,
	n: vec3<f32>,
	t_vec: vec3<f32>,
	v: vec3<f32>,
	base_color: vec3<f32>,
	metallic: f32,
	roughness: f32,
	draw_layer: u32,
	rim_aniso: vec4<f32>,
	backlight_color: vec3<f32>,
) -> vec3<f32> {
	return cluster_light_radiance_features_shadowed(light, world_pos, n, t_vec, v, base_color, metallic, roughness, draw_layer, vec4<f32>(1.0, 1.0, 1.0, 1.0), rim_aniso, backlight_color);
}
`

const clusteredStorageFeaturesWGSL = clusterLightRadianceFeaturesWGSL + `
fn shade_pbr_clustered_features_lobes_layered_shadows_ao(
	world_pos: vec3<f32>,
	normal: vec3<f32>,
	tangent: vec3<f32>,
	view_dir: vec3<f32>,
	base_color: vec3<f32>,
	metallic: f32,
	roughness: f32,
	shadow_vis: vec3<f32>,
	point_vis: vec4<f32>,
	spot_vis: vec4<f32>,
	frag_pos: vec4<f32>,
	draw_layer: u32,
	ao: f32,
	rim_aniso: vec4<f32>,
	backlight_color: vec3<f32>,
	sheen: vec4<f32>,
	subsurface: vec4<f32>,
	ss_wrap: f32,
) -> vec3<f32> {
	var lo = shade_pbr_features_lobes_layered_shadows_ao(world_pos, normal, tangent, view_dir, base_color, metallic, roughness, shadow_vis, point_vis, spot_vis, draw_layer, ao, rim_aniso, backlight_color, sheen, subsurface, ss_wrap);
	let tiles_x = cluster_params.grid_info.x;
	let tiles_y = cluster_params.grid_info.y;
	if (tiles_x == 0u || tiles_y == 0u) {
		return lo;
	}
	let n = normalize(normal);
	let v = normalize(view_dir);
	let vp_w = max(cluster_params.viewport_depth.x, 1.0);
	let vp_h = max(cluster_params.viewport_depth.y, 1.0);
	let tx = min(u32(max(frag_pos.x, 0.0) / vp_w * f32(tiles_x)), tiles_x - 1u);
	let ty = min(u32(max(frag_pos.y, 0.0) / vp_h * f32(tiles_y)), tiles_y - 1u);
	let view_pos = camera.view * vec4<f32>(world_pos, 1.0);
	let slice_z = cluster_find_slice(-view_pos.z);
	let cell = cluster_cells[(slice_z * tiles_y + ty) * tiles_x + tx];
	for (var i: u32 = 0u; i < cell.y; i = i + 1u) {
		let light_idx = cluster_indices[cell.x + i];
		lo = lo + cluster_light_radiance_features_lobes_shadows(cluster_lights[light_idx], world_pos, n, tangent, v, base_color, metallic, roughness, draw_layer, point_vis, spot_vis, rim_aniso, backlight_color, sheen, subsurface, ss_wrap);
	}
	return lo;
}

fn shade_pbr_clustered_features_lobes_layered_spots_ao(
	world_pos: vec3<f32>,
	normal: vec3<f32>,
	tangent: vec3<f32>,
	view_dir: vec3<f32>,
	base_color: vec3<f32>,
	metallic: f32,
	roughness: f32,
	shadow_vis: f32,
	point0_vis: f32,
	spot_vis: vec4<f32>,
	frag_pos: vec4<f32>,
	draw_layer: u32,
	ao: f32,
	rim_aniso: vec4<f32>,
	backlight_color: vec3<f32>,
	sheen: vec4<f32>,
	subsurface: vec4<f32>,
	ss_wrap: f32,
) -> vec3<f32> {
	return shade_pbr_clustered_features_lobes_layered_shadows_ao(world_pos, normal, tangent, view_dir, base_color, metallic, roughness, vec3<f32>(shadow_vis), vec4<f32>(point0_vis, 1.0, 1.0, 1.0), spot_vis, frag_pos, draw_layer, ao, rim_aniso, backlight_color, sheen, subsurface, ss_wrap);
}

fn shade_pbr_clustered_features_layered_spots_ao(
	world_pos: vec3<f32>,
	normal: vec3<f32>,
	tangent: vec3<f32>,
	view_dir: vec3<f32>,
	base_color: vec3<f32>,
	metallic: f32,
	roughness: f32,
	shadow_vis: f32,
	point0_vis: f32,
	spot_vis: vec4<f32>,
	frag_pos: vec4<f32>,
	draw_layer: u32,
	ao: f32,
	rim_aniso: vec4<f32>,
	backlight_color: vec3<f32>,
) -> vec3<f32> {
	return shade_pbr_clustered_features_lobes_layered_spots_ao(world_pos, normal, tangent, view_dir, base_color, metallic, roughness, shadow_vis, point0_vis, spot_vis, frag_pos, draw_layer, ao, rim_aniso, backlight_color, vec4<f32>(0.0, 0.0, 0.0, 0.0), vec4<f32>(0.0, 0.0, 0.0, 0.0), 0.0);
}

fn shade_pbr_clustered_features_layered(
	world_pos: vec3<f32>,
	normal: vec3<f32>,
	tangent: vec3<f32>,
	view_dir: vec3<f32>,
	base_color: vec3<f32>,
	metallic: f32,
	roughness: f32,
	shadow_vis: f32,
	point0_vis: f32,
	spot0_vis: f32,
	frag_pos: vec4<f32>,
	draw_layer: u32,
	rim_aniso: vec4<f32>,
	backlight_color: vec3<f32>,
) -> vec3<f32> {
	return shade_pbr_clustered_features_layered_spots_ao(world_pos, normal, tangent, view_dir, base_color, metallic, roughness, shadow_vis, point0_vis, vec4<f32>(spot0_vis, 1.0, 1.0, 1.0), frag_pos, draw_layer, 1.0, rim_aniso, backlight_color);
}
`

const clusteredFallbackFeaturesWGSL = clusterLightRadianceFeaturesWGSL + `
fn shade_pbr_clustered_features_lobes_layered_shadows_ao(
	world_pos: vec3<f32>,
	normal: vec3<f32>,
	tangent: vec3<f32>,
	view_dir: vec3<f32>,
	base_color: vec3<f32>,
	metallic: f32,
	roughness: f32,
	shadow_vis: vec3<f32>,
	point_vis: vec4<f32>,
	spot_vis: vec4<f32>,
	frag_pos: vec4<f32>,
	draw_layer: u32,
	ao: f32,
	rim_aniso: vec4<f32>,
	backlight_color: vec3<f32>,
	sheen: vec4<f32>,
	subsurface: vec4<f32>,
	ss_wrap: f32,
) -> vec3<f32> {
	var lo = shade_pbr_features_lobes_layered_shadows_ao(world_pos, normal, tangent, view_dir, base_color, metallic, roughness, shadow_vis, point_vis, spot_vis, draw_layer, ao, rim_aniso, backlight_color, sheen, subsurface, ss_wrap);
	let n = normalize(normal);
	let v = normalize(view_dir);
	let count = min(fallback_lights.info.x, 16u);
	for (var i: u32 = 0u; i < count; i = i + 1u) {
		lo = lo + cluster_light_radiance_features_lobes_shadows(fallback_lights.local[i], world_pos, n, tangent, v, base_color, metallic, roughness, draw_layer, point_vis, spot_vis, rim_aniso, backlight_color, sheen, subsurface, ss_wrap);
	}
	return lo;
}

fn shade_pbr_clustered_features_lobes_layered_spots_ao(
	world_pos: vec3<f32>,
	normal: vec3<f32>,
	tangent: vec3<f32>,
	view_dir: vec3<f32>,
	base_color: vec3<f32>,
	metallic: f32,
	roughness: f32,
	shadow_vis: f32,
	point0_vis: f32,
	spot_vis: vec4<f32>,
	frag_pos: vec4<f32>,
	draw_layer: u32,
	ao: f32,
	rim_aniso: vec4<f32>,
	backlight_color: vec3<f32>,
	sheen: vec4<f32>,
	subsurface: vec4<f32>,
	ss_wrap: f32,
) -> vec3<f32> {
	return shade_pbr_clustered_features_lobes_layered_shadows_ao(world_pos, normal, tangent, view_dir, base_color, metallic, roughness, vec3<f32>(shadow_vis), vec4<f32>(point0_vis, 1.0, 1.0, 1.0), spot_vis, frag_pos, draw_layer, ao, rim_aniso, backlight_color, sheen, subsurface, ss_wrap);
}

fn shade_pbr_clustered_features_layered_spots_ao(
	world_pos: vec3<f32>,
	normal: vec3<f32>,
	tangent: vec3<f32>,
	view_dir: vec3<f32>,
	base_color: vec3<f32>,
	metallic: f32,
	roughness: f32,
	shadow_vis: f32,
	point0_vis: f32,
	spot_vis: vec4<f32>,
	frag_pos: vec4<f32>,
	draw_layer: u32,
	ao: f32,
	rim_aniso: vec4<f32>,
	backlight_color: vec3<f32>,
) -> vec3<f32> {
	return shade_pbr_clustered_features_lobes_layered_spots_ao(world_pos, normal, tangent, view_dir, base_color, metallic, roughness, shadow_vis, point0_vis, spot_vis, frag_pos, draw_layer, ao, rim_aniso, backlight_color, vec4<f32>(0.0, 0.0, 0.0, 0.0), vec4<f32>(0.0, 0.0, 0.0, 0.0), 0.0);
}

fn shade_pbr_clustered_features_layered(
	world_pos: vec3<f32>,
	normal: vec3<f32>,
	tangent: vec3<f32>,
	view_dir: vec3<f32>,
	base_color: vec3<f32>,
	metallic: f32,
	roughness: f32,
	shadow_vis: f32,
	point0_vis: f32,
	spot0_vis: f32,
	frag_pos: vec4<f32>,
	draw_layer: u32,
	rim_aniso: vec4<f32>,
	backlight_color: vec3<f32>,
) -> vec3<f32> {
	return shade_pbr_clustered_features_layered_spots_ao(world_pos, normal, tangent, view_dir, base_color, metallic, roughness, shadow_vis, point0_vis, vec4<f32>(spot0_vis, 1.0, 1.0, 1.0), frag_pos, draw_layer, 1.0, rim_aniso, backlight_color);
}
`

// ClusteredFeaturesWGSL returns the feature-aware clustered shading functions (shade_pbr_clustered_features_layered_spots_ao,
// shade_pbr_clustered_features_layered, cluster_light_radiance_features_shadowed and cluster_light_radiance_features,
// with shade_pbr_clustered_features_lobes_layered_spots_ao and cluster_light_radiance_features_lobes_shadowed taking
// the sheen, subsurface and ss_wrap arguments [MaterialFeaturesWGSL] describes)
// for either the storage-buffer path (fallback == false) or the uniform-buffer fallback path (fallback == true).
// Append it after [ClusteredLocalBindingsWGSL] (or [ClusteredFallbackLocalBindingsWGSL]) and [MaterialFeaturesWGSL]
// in feature-enabled pipeline variants.
func ClusteredFeaturesWGSL(fallback bool) string {
	if fallback {
		return clusteredFallbackFeaturesWGSL
	}
	return clusteredStorageFeaturesWGSL
}
