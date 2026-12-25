package scenemodel

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	sceneSurfaceUniformSize        = 768
	sceneSurfaceDefaultRingCap     = 32
	sceneSurfaceMaxUnframedRingCap = 1024
	sceneSurfaceMaxUnframedRetired = 8
	sceneSurfaceMaxWGSLBytes       = 65536
)

func textureUVEqual(a, b render3d.TextureUV) bool {
	a = a.Sanitized()
	b = b.Sanitized()
	an := a.Transform.Normalized()
	bn := b.Transform.Normalized()
	return a.UVSet == b.UVSet &&
		an.Scale == bn.Scale &&
		an.Offset == bn.Offset &&
		an.Rotation == bn.Rotation &&
		an.Center == bn.Center
}

// hasSurfaceExtras reports whether m has a map or an environment only the surface-map pipeline draws.
func hasSurfaceExtras(m *Material) bool {
	return m.AlphaMap != nil ||
		(m.BumpMap != nil && effectiveNormalScale(m.BumpScale) != 0) ||
		m.DisplacementMap != nil ||
		m.DetailAlbedoTexture != nil ||
		m.DetailNormalTexture != nil ||
		m.DetailMaskTexture != nil ||
		m.AnisotropyFlowMap != nil ||
		m.EnvMap != nil
}

// sharedUVs returns the UV set and transform that every core map of m reads when they are the same, the set is not 0 and the standard pipelines can draw it, which sample every map at one vertex UV: Renderer uploads that set as the vertex UV of the parts drawing m (vertexUVSet) and transforms it by materialUVTransform. ok is false for a material on UV set 0, one whose maps read different sets or transforms, one with a transform pivot, and one that needs the surface-map pipeline for another reason.
func sharedUVs(m *Material) (uv render3d.TextureUV, ok bool) {
	raw := &m.SlotUVs
	if m.UVTexCoord != 1 && raw.BaseColor.UVSet == 0 && raw.MetallicRoughness.UVSet == 0 && raw.Normal.UVSet == 0 && raw.Occlusion.UVSet == 0 && raw.Emissive.UVSet == 0 {
		return render3d.TextureUV{}, false
	}
	if m.Shader != nil || m.ShaderGraph != nil || m.Triplanar || hasSurfaceExtras(m) {
		return render3d.TextureUV{}, false
	}
	resolved := resolveMaterialSlotUVs(m)
	// Without a map the set is the material's own.
	uv = resolved.BaseColor
	found := false
	for _, s := range [...]struct {
		tex           *Texture
		raw, resolved render3d.TextureUV
	}{
		{m.BaseColorTexture, raw.BaseColor, resolved.BaseColor},
		{m.MetallicRoughnessTexture, raw.MetallicRoughness, resolved.MetallicRoughness},
		{m.NormalTexture, raw.Normal, resolved.Normal},
		{m.OcclusionTexture, raw.Occlusion, resolved.Occlusion},
		{m.EmissiveTexture, raw.Emissive, resolved.Emissive},
	} {
		if s.tex == nil && s.raw.Sanitized().IsIdentity() {
			continue
		}
		if found && !textureUVEqual(s.resolved, uv) {
			return render3d.TextureUV{}, false
		}
		uv, found = s.resolved, true
	}
	if uv.UVSet == 0 || !uv.Transform.IsIdentity() && uv.Transform.Center != (math3d.Vec2{}) {
		return render3d.TextureUV{}, false
	}
	return uv, true
}

// vertexUVSet returns the UV set Renderer uploads as the vertex UVs of the parts drawing m: the one sharedUVs returns, or 0.
func vertexUVSet(m *Material) uint8 {
	uv, _ := sharedUVs(m)
	return uv.UVSet
}

// materialUVTransform returns the scale and offset, and the rotation in radians, the standard pipelines transform the vertex UVs of the parts drawing m by: those of the maps' shared UVs (sharedUVs), or UVTransform with UVRotation.
func materialUVTransform(m *Material) (render3d.UVTransform, float32) {
	if uv, ok := sharedUVs(m); ok {
		n := uv.Transform.Normalized()
		return render3d.UVTransform{Scale: n.Scale, Offset: n.Offset}, n.Rotation
	}
	tf := sanitizeUVTransform(m.UVTransform)
	switch {
	case isFinite32(m.UVRotation) && m.UVRotation != 0:
		return tf, m.UVRotation
	case isFinite32(m.UVTransform.Rotation):
		return tf, m.UVTransform.Rotation
	}
	return tf, 0
}

// drawsSurfaceMaps reports whether pr draws on the surface-map pipeline. A material whose maps share another set than 0 does too while the part's vertex UVs still hold set 0, which syncVertexUVSets leaves so for a frame when the mesh of the set is uploading, since that pipeline reads the sets on its own.
func (pr *partRecord) drawsSurfaceMaps() bool {
	m := &pr.part.Material
	return drawsSurfaceMaps(m) || pr.uvSet == 0 && vertexUVSet(m) != 0
}

// drawsSurfaceMaps reports whether m requires scenemodel's surface-map pipeline:
// distinct per-slot UV transforms/channels, a non-zero pivot Center
// on a non-identity UVTransform, AlphaMap, BumpMap, vertex DisplacementMap,
// Detail maps, AnisotropyFlowMap, or per-material EnvMap override. Materials whose
// active slots share one UV set and transform (UVTransform and UVRotation on set 0,
// sharedUVs on another) with Center == (0, 0)
// remain on the standard PBR path (preserving shadows, clearcoat, decals, SSAO,
// depth, instancing, transmission, toon, and GPU skinning).
func drawsSurfaceMaps(m *Material) bool {
	if m == nil || m.Shader != nil || m.ShaderGraph != nil || m.Triplanar {
		return false
	}
	if hasSurfaceExtras(m) {
		return true
	}
	if _, ok := sharedUVs(m); ok {
		return false
	}
	if m.UVTexCoord == 1 {
		return true
	}
	globalTF := m.UVTransform.Sanitized()
	if globalTF.Rotation == 0 && isFinite32(m.UVRotation) && m.UVRotation != 0 {
		globalTF.Rotation = m.UVRotation
	}
	if !globalTF.IsIdentity() && globalTF.Center != (math3d.Vec2{}) {
		return true
	}
	baseGlobal := render3d.TextureUV{Transform: globalTF, UVSet: 0}
	resolved := resolveMaterialSlotUVs(m)
	if resolved.UsesUV2() {
		return true
	}
	activeCore := [5]struct {
		tex  *Texture
		slot render3d.TextureUV
	}{
		{m.BaseColorTexture, resolved.BaseColor},
		{m.MetallicRoughnessTexture, resolved.MetallicRoughness},
		{m.NormalTexture, resolved.Normal},
		{m.OcclusionTexture, resolved.Occlusion},
		{m.EmissiveTexture, resolved.Emissive},
	}
	for _, s := range activeCore {
		if s.tex == nil {
			continue
		}
		if !textureUVEqual(s.slot, baseGlobal) {
			return true
		}
		if !s.slot.Transform.IsIdentity() && s.slot.Transform.Center != (math3d.Vec2{}) {
			return true
		}
	}
	rawSlots := [render3d.SurfaceMapSlotCount]render3d.TextureUV{
		m.SlotUVs.BaseColor, m.SlotUVs.MetallicRoughness, m.SlotUVs.Normal,
		m.SlotUVs.Occlusion, m.SlotUVs.Emissive, m.SlotUVs.Alpha,
		m.SlotUVs.Bump, m.SlotUVs.Displacement, m.SlotUVs.Detail, m.SlotUVs.FlowMap,
	}
	for _, s := range rawSlots {
		s = s.Sanitized()
		if s.UVSet == 1 {
			return true
		}
		if !s.Transform.IsIdentity() && (!textureUVEqual(s, baseGlobal) || s.Transform.Center != (math3d.Vec2{})) {
			return true
		}
	}
	return false
}

// resolveMaterialSlotUVs merges global Material.UVTransform / UVRotation /
// UVTexCoord with per-slot Material.SlotUVs so slots without explicit overrides
// inherit global material UV settings while explicit slot transforms and UV sets
// stay completely independent.
func resolveMaterialSlotUVs(m *Material) render3d.MaterialSlotUVs {
	globalTF := m.UVTransform.Sanitized()
	if globalTF.Rotation == 0 && isFinite32(m.UVRotation) && m.UVRotation != 0 {
		globalTF.Rotation = m.UVRotation
	}
	var globalSet uint8
	if m.UVTexCoord == 1 {
		globalSet = 1
	}
	merge := func(slot render3d.TextureUV) render3d.TextureUV {
		slot = slot.Sanitized()
		if slot.Transform.IsIdentity() && !globalTF.IsIdentity() {
			slot.Transform = globalTF
		}
		if slot.UVSet == 0 && globalSet != 0 {
			slot.UVSet = globalSet
		}
		return slot
	}
	out := render3d.MaterialSlotUVs{
		BaseColor:         merge(m.SlotUVs.BaseColor),
		MetallicRoughness: merge(m.SlotUVs.MetallicRoughness),
		Normal:            merge(m.SlotUVs.Normal),
		Occlusion:         merge(m.SlotUVs.Occlusion),
		Emissive:          merge(m.SlotUVs.Emissive),
		Alpha:             merge(m.SlotUVs.Alpha),
		Bump:              merge(m.SlotUVs.Bump),
		Displacement:      merge(m.SlotUVs.Displacement),
		Detail:            merge(m.SlotUVs.Detail),
		FlowMap:           merge(m.SlotUVs.FlowMap),
	}
	if out.Detail.UVSet == 0 && m.DetailUVSet == 1 {
		out.Detail.UVSet = 1
	}
	return out
}

func sceneSurfaceFlagsFor(m *Material, hasUV2, hasVertexColors, hasTangents bool) render3d.SurfaceMapFeatureFlags {
	var f render3d.SurfaceMapFeatureFlags
	resolvedUVs := resolveMaterialSlotUVs(m)
	if hasUV2 && resolvedUVs.UsesUV2() {
		f |= render3d.SurfaceMapFlagUV2
	}
	if m.AlphaMap != nil {
		f |= render3d.SurfaceMapFlagAlphaMap
	}
	if m.BumpMap != nil && effectiveNormalScale(m.BumpScale) != 0 {
		f |= render3d.SurfaceMapFlagBumpMap
	}
	if m.DisplacementMap != nil {
		f |= render3d.SurfaceMapFlagDisplacement
	}
	if m.DetailAlbedoTexture != nil || m.DetailNormalTexture != nil || m.DetailMaskTexture != nil {
		f |= render3d.SurfaceMapFlagDetail
	}
	if m.AnisotropyFlowMap != nil {
		f |= render3d.SurfaceMapFlagFlowMap | render3d.SurfaceMapFlagAnisotropy
	} else if isFinite32(m.Anisotropy.Strength) && m.Anisotropy.Strength != 0 {
		f |= render3d.SurfaceMapFlagAnisotropy
	}
	if hasVertexColors {
		f |= render3d.SurfaceMapFlagVertexColors
	}
	if hasTangents {
		f |= render3d.SurfaceMapFlagTangents
	}
	return f
}

func sceneSurfaceExtraKey(flags render3d.SurfaceMapFeatureFlags) render3d.SurfaceMapFeatureFlags {
	const mask = render3d.SurfaceMapFlagAlphaMap |
		render3d.SurfaceMapFlagBumpMap |
		render3d.SurfaceMapFlagDisplacement |
		render3d.SurfaceMapFlagDetail |
		render3d.SurfaceMapFlagFlowMap
	return flags & mask
}

// sceneSurfaceMapWGSL builds a lazy, minimal WGSL shader variant for scenemodel's
// surface-map path. Group 0 is Camera, Group 1 is scene lights + fog + scene_env
// + active env cubemap (1 texture, 1 sampler), Group 2 is the dynamic-offset
// SceneSurfaceUniform + 5 core PBR textures/samplers (5 textures, 5 samplers),
// and Group 3 (optional) binds only the active extra maps (<= 6 fragment textures
// and <= 1 vertex texture). Total stays <= 12 fragment textures/samplers and well
// under the 65,536-byte WGSL limit.
func sceneSurfaceMapWGSL(flags render3d.SurfaceMapFeatureFlags) string {
	var sb strings.Builder
	sb.Grow(16 * 1024)

	sb.WriteString(render3d.CameraWGSL)
	sb.WriteString(render3d.DepthLayerWGSL)
	sb.WriteString("\n")
	sb.WriteString(render3d.FogWGSL)
	sb.WriteString(render3d.FogCameraWGSL)
	sb.WriteString(sceneTonemapWGSL)
	sb.WriteString(`
struct DirectionalLightUniform {
	to_light: vec4<f32>,
	color: vec4<f32>,
}

struct PointLightUniform {
	position_range: vec4<f32>,
	color: vec4<f32>,
}

struct SpotLightUniform {
	position_range: vec4<f32>,
	direction_scale: vec4<f32>,
	color_offset: vec4<f32>,
}

struct LightRigUniform {
	ambient: vec4<f32>,
	counts: vec4<u32>,
	directional: array<DirectionalLightUniform, 4>,
	point: array<PointLightUniform, 16>,
	spot: array<SpotLightUniform, 8>,
	dir_masks: vec4<u32>,
	point_masks: array<vec4<u32>, 4>,
	spot_masks: array<vec4<u32>, 2>,
	spot_cookie_vp: array<mat4x4<f32>, 8>,
	spot_cookie_uv: array<vec4<f32>, 8>,
	point_cookie_inv_rot: array<vec4<f32>, 16>,
	point_cookie_uv: array<vec4<f32>, 16>,
}

struct SceneEnvUniform {
	params: vec4<f32>,
	extra: vec4<f32>,
	viewport: vec4<f32>,
}

struct SceneSurfaceUniform {
	model: mat4x4<f32>,
	normal_matrix: mat4x4<f32>,
	base_color: vec4<f32>,
	emissive_normal: vec4<f32>,
	pbr_params: vec4<f32>,
	flags: vec4<f32>,
	surface_params: vec4<f32>,
	aniso_detail: vec4<f32>,
	env_rot_quat: vec4<f32>,
	env_params: vec4<f32>,
	feature_flags: vec4<f32>,
	ibl_params: vec4<f32>,
	sh: array<vec4<f32>, 9>,
	uv_rows: array<vec4<f32>, 20>,
	layer_meta: vec4<u32>,
}

@group(1) @binding(0) var<uniform> lights: LightRigUniform;
@group(1) @binding(1) var<uniform> fog: Fog;
@group(1) @binding(2) var<uniform> scene_env: SceneEnvUniform;
@group(1) @binding(3) var env_cube: texture_cube<f32>;
@group(1) @binding(4) var env_samp: sampler;

@group(2) @binding(0) var<uniform> sm_draw: SceneSurfaceUniform;
@group(2) @binding(1) var base_tex: texture_2d<f32>;
@group(2) @binding(2) var base_samp: sampler;
@group(2) @binding(3) var mr_tex: texture_2d<f32>;
@group(2) @binding(4) var mr_samp: sampler;
@group(2) @binding(5) var norm_tex: texture_2d<f32>;
@group(2) @binding(6) var norm_samp: sampler;
@group(2) @binding(7) var occ_tex: texture_2d<f32>;
@group(2) @binding(8) var occ_samp: sampler;
@group(2) @binding(9) var emis_tex: texture_2d<f32>;
@group(2) @binding(10) var emis_samp: sampler;
`)

	extraBind := 0
	if flags&render3d.SurfaceMapFlagAlphaMap != 0 {
		fmt.Fprintf(&sb, "@group(3) @binding(%d) var alpha_tex: texture_2d<f32>;\n", extraBind)
		fmt.Fprintf(&sb, "@group(3) @binding(%d) var alpha_samp: sampler;\n", extraBind+1)
		extraBind += 2
	}
	if flags&render3d.SurfaceMapFlagBumpMap != 0 {
		fmt.Fprintf(&sb, "@group(3) @binding(%d) var bump_tex: texture_2d<f32>;\n", extraBind)
		fmt.Fprintf(&sb, "@group(3) @binding(%d) var bump_samp: sampler;\n", extraBind+1)
		extraBind += 2
	}
	if flags&render3d.SurfaceMapFlagDisplacement != 0 {
		fmt.Fprintf(&sb, "@group(3) @binding(%d) var disp_tex: texture_2d<f32>;\n", extraBind)
		fmt.Fprintf(&sb, "@group(3) @binding(%d) var disp_samp: sampler;\n", extraBind+1)
		extraBind += 2
	}
	if flags&render3d.SurfaceMapFlagDetail != 0 {
		fmt.Fprintf(&sb, "@group(3) @binding(%d) var detail_albedo_tex: texture_2d<f32>;\n", extraBind)
		fmt.Fprintf(&sb, "@group(3) @binding(%d) var detail_albedo_samp: sampler;\n", extraBind+1)
		fmt.Fprintf(&sb, "@group(3) @binding(%d) var detail_normal_tex: texture_2d<f32>;\n", extraBind+2)
		fmt.Fprintf(&sb, "@group(3) @binding(%d) var detail_normal_samp: sampler;\n", extraBind+3)
		fmt.Fprintf(&sb, "@group(3) @binding(%d) var detail_mask_tex: texture_2d<f32>;\n", extraBind+4)
		fmt.Fprintf(&sb, "@group(3) @binding(%d) var detail_mask_samp: sampler;\n", extraBind+5)
		extraBind += 6
	}
	if flags&render3d.SurfaceMapFlagFlowMap != 0 {
		fmt.Fprintf(&sb, "@group(3) @binding(%d) var flow_tex: texture_2d<f32>;\n", extraBind)
		fmt.Fprintf(&sb, "@group(3) @binding(%d) var flow_samp: sampler;\n", extraBind+1)
	}

	sb.WriteString(`
fn linear_to_srgb_ch(c: f32) -> f32 {
	let x = clamp(c, 0.0, 1.0);
	if (x <= 0.0031308) {
		return x * 12.92;
	}
	return 1.055 * pow(max(x, 1e-5), 1.0 / 2.4) - 0.055;
}

fn linear_to_srgb(rgb: vec3<f32>) -> vec3<f32> {
	return vec3<f32>(linear_to_srgb_ch(rgb.x), linear_to_srgb_ch(rgb.y), linear_to_srgb_ch(rgb.z));
}

fn sm_safe_norm(v: vec3<f32>, fb: vec3<f32>) -> vec3<f32> {
	let l2 = dot(v, v);
	if (l2 > 1e-12) {
		return v / sqrt(l2);
	}
	return fb;
}

fn sm_select_uv(uv0: vec2<f32>, uv1: vec2<f32>, row0: vec4<f32>, row1: vec4<f32>) -> vec2<f32> {
	var uv = uv0;
	if (row0.w > 0.5) {
		uv = uv1;
	}
	return vec2<f32>(
		row0.x * uv.x + row0.y * uv.y + row0.z,
		row1.x * uv.x + row1.y * uv.y + row1.z,
	);
}

// A negative scale mirrors the map along U or V (render3d.TextureUV.EncodeRows).
fn sm_u_sign(mirror: f32) -> f32 {
	return select(1.0, -1.0, (mirror > 0.5 && mirror < 1.5) || mirror > 2.5);
}

fn sm_v_sign(mirror: f32) -> f32 {
	return select(1.0, -1.0, mirror > 1.5);
}

fn sm_pow5(x: f32) -> f32 {
	let c = clamp(x, 0.0, 1.0);
	let c2 = c * c;
	return c2 * c2 * c;
}

fn sm_quat_rotate(q: vec4<f32>, v: vec3<f32>) -> vec3<f32> {
	let u = q.xyz;
	let t = cross(u, v) * 2.0;
	return v + t * q.w + cross(u, t);
}

fn sm_env_brdf_approx(f0: vec3<f32>, roughness: f32, n_dot_v: f32) -> vec3<f32> {
	let c0 = vec4<f32>(-1.0, -0.0275, -0.572, 0.022);
	let c1 = vec4<f32>(1.0, 0.0425, 1.04, -0.04);
	let r = roughness * c0 + c1;
	let a004 = min(r.x * r.x, exp2(-9.28 * n_dot_v)) * r.x + r.y;
	let ab = vec2<f32>(-1.04, 1.04) * a004 + r.zw;
	return f0 * ab.x + vec3<f32>(ab.y);
}

fn sm_eval_sh(n: vec3<f32>) -> vec3<f32> {
	let d = sm_safe_norm(n, vec3<f32>(0.0, 1.0, 0.0));
	var e = sm_draw.sh[0].xyz * 0.28209479;
	e = e + sm_draw.sh[1].xyz * (0.48860251 * d.y);
	e = e + sm_draw.sh[2].xyz * (0.48860251 * d.z);
	e = e + sm_draw.sh[3].xyz * (0.48860251 * d.x);
	e = e + sm_draw.sh[4].xyz * (1.09254843 * d.x * d.y);
	e = e + sm_draw.sh[5].xyz * (1.09254843 * d.y * d.z);
	e = e + sm_draw.sh[6].xyz * (0.31539157 * (3.0 * d.z * d.z - 1.0));
	e = e + sm_draw.sh[7].xyz * (1.09254843 * d.x * d.z);
	e = e + sm_draw.sh[8].xyz * (0.54627422 * (d.x * d.x - d.y * d.y));
	return max(e, vec3<f32>(0.0, 0.0, 0.0));
}

fn sm_fallback_t(geom_n: vec3<f32>) -> vec3<f32> {
	var up_ref = vec3<f32>(0.0, 1.0, 0.0);
	if (geom_n.y > 0.99) {
		up_ref = vec3<f32>(0.0, 0.0, -1.0);
	} else if (geom_n.y < -0.99) {
		up_ref = vec3<f32>(0.0, 0.0, 1.0);
	}
	return sm_safe_norm(cross(up_ref, geom_n), vec3<f32>(1.0, 0.0, 0.0));
}

fn sm_cotan_t(geom_n: vec3<f32>, dp1: vec3<f32>, dp2: vec3<f32>, duv1: vec2<f32>, duv2: vec2<f32>) -> vec3<f32> {
	let det = duv1.x * duv2.y - duv1.y * duv2.x;
	if (abs(det) > 1e-10) {
		let t_raw = (dp1 * duv2.y - dp2 * duv1.y) / det;
		let t_ortho = t_raw - geom_n * dot(geom_n, t_raw);
		if (dot(t_ortho, t_ortho) > 1e-10) {
			return normalize(t_ortho);
		}
	}
	return sm_fallback_t(geom_n);
}

fn sm_cotan_b(geom_n: vec3<f32>, t_vec: vec3<f32>, dp1: vec3<f32>, dp2: vec3<f32>, duv1: vec2<f32>, duv2: vec2<f32>) -> vec3<f32> {
	let det = duv1.x * duv2.y - duv1.y * duv2.x;
	if (abs(det) > 1e-10) {
		let b_raw = -(dp2 * duv1.x - dp1 * duv2.x) / det;
		let b_ortho = b_raw - geom_n * dot(geom_n, b_raw);
		if (dot(b_ortho, b_ortho) > 1e-10) {
			return normalize(b_ortho);
		}
	}
	return cross(geom_n, t_vec);
}

fn sm_pt_atten(dist_sq: f32, light_range: f32) -> f32 {
	let inv = 1.0 / max(dist_sq, 1e-4);
	if (light_range <= 0.0) {
		return inv;
	}
	let r2 = dist_sq / (light_range * light_range);
	let w = clamp(1.0 - r2 * r2, 0.0, 1.0);
	return inv * w * w;
}

fn sm_spot_atten(spot_dir: vec3<f32>, l: vec3<f32>, scale: f32, offset: f32) -> f32 {
	let cd = dot(spot_dir, -l);
	let a = clamp(cd * scale + offset, 0.0, 1.0);
	return a * a;
}

fn sm_light_mask_u32(v: vec4<u32>, lane: u32) -> u32 {
	if (lane == 0u) { return v.x; }
	if (lane == 1u) { return v.y; }
	if (lane == 2u) { return v.z; }
	return v.w;
}

fn sm_light_mask_matches(light_mask: u32, draw_layer: u32) -> bool {
	var eff_layer = draw_layer;
	if (eff_layer == 0u) {
		eff_layer = 1u;
	}
	if (light_mask == 0u) {
		return true;
	}
	return (light_mask & eff_layer) != 0u;
}

fn sm_brdf_iso(n: vec3<f32>, v: vec3<f32>, l: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32) -> vec3<f32> {
	let ndl = max(dot(n, l), 0.0);
	if (ndl <= 0.0) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let ndv = max(dot(n, v), 1e-4);
	let h = sm_safe_norm(v + l, n);
	let ndh = max(dot(n, h), 0.0);
	let vdh = max(dot(v, h), 0.0);
	let a = roughness * roughness;
	let a2 = a * a;
	let f0 = mix(vec3<f32>(0.04, 0.04, 0.04), base_color, metallic);
	let pi = 3.14159265359;
	let denom = ndh * ndh * (a2 - 1.0) + 1.0;
	let d = a2 / max(pi * denom * denom, 1e-7);
	let gv = ndl * sqrt(ndv * ndv * (1.0 - a2) + a2);
	let gl = ndv * sqrt(ndl * ndl * (1.0 - a2) + a2);
	let vis = 0.5 / max(gv + gl, 1e-5);
	let f = f0 + (vec3<f32>(1.0, 1.0, 1.0) - f0) * sm_pow5(1.0 - vdh);
	return ((vec3<f32>(1.0, 1.0, 1.0) - f) * (1.0 - metallic) * base_color * (1.0 / pi) + f * (d * vis)) * ndl;
}
`)

	if flags&render3d.SurfaceMapFlagDetail != 0 {
		sb.WriteString(`
fn sm_blend_rnm(base_n: vec3<f32>, detail_n: vec3<f32>) -> vec3<f32> {
	let t = base_n + vec3<f32>(0.0, 0.0, 1.0);
	let u = detail_n * vec3<f32>(-1.0, -1.0, 1.0);
	if (t.z <= 1e-5) {
		return base_n;
	}
	return sm_safe_norm(t * dot(t, u) - u * t.z, base_n);
}

fn sm_overlay_ch(a: f32, b: f32) -> f32 {
	let ac = clamp(a, 0.0, 1.0);
	let bc = clamp(b, 0.0, 1.0);
	if (ac < 0.5) {
		return 2.0 * ac * bc;
	}
	return 1.0 - 2.0 * (1.0 - ac) * (1.0 - bc);
}

fn sm_blend_detail_albedo(base_c: vec3<f32>, detail_c: vec3<f32>, mask: f32, mode: f32) -> vec3<f32> {
	let m = clamp(mask, 0.0, 1.0);
	if (m <= 0.0) {
		return base_c;
	}
	var blended = base_c * detail_c;
	if (mode > 0.5 && mode < 1.5) {
		blended = base_c + detail_c;
	} else if (mode >= 1.5) {
		blended = vec3<f32>(sm_overlay_ch(base_c.x, detail_c.x), sm_overlay_ch(base_c.y, detail_c.y), sm_overlay_ch(base_c.z, detail_c.z));
	}
	return mix(base_c, blended, m);
}
`)
	}

	if flags&render3d.SurfaceMapFlagBumpMap != 0 {
		sb.WriteString(`
fn sm_perturb_bump(geom_n: vec3<f32>, dp1: vec3<f32>, dp2: vec3<f32>, dhdx: f32, dhdy: f32, bump_scale: f32) -> vec3<f32> {
	if (abs(bump_scale) <= 1e-8) {
		return geom_n;
	}
	let v_r1 = cross(dp2, geom_n);
	let v_r2 = cross(geom_n, dp1);
	let f_det = dot(dp1, v_r1);
	if (abs(f_det) <= 1e-10) {
		return geom_n;
	}
	let d_sign = select(-1.0, 1.0, f_det >= 0.0);
	let surf_grad = d_sign * (dhdx * v_r1 + dhdy * v_r2);
	return sm_safe_norm(abs(f_det) * geom_n - surf_grad * bump_scale, geom_n);
}
`)
	}

	if flags&(render3d.SurfaceMapFlagAnisotropy|render3d.SurfaceMapFlagFlowMap) != 0 {
		sb.WriteString(`
fn sm_aniso_tangent(n: vec3<f32>, base_t: vec3<f32>, scalar_rot: f32, flow_rg: vec2<f32>, has_flow: f32) -> vec3<f32> {
	var t = base_t - n * dot(n, base_t);
	if (dot(t, t) > 1e-10) {
		t = normalize(t);
	} else {
		var ref_ax = vec3<f32>(1.0, 0.0, 0.0);
		if (abs(n.x) > 0.99) {
			ref_ax = vec3<f32>(0.0, 0.0, 1.0);
		}
		t = sm_safe_norm(ref_ax - n * dot(n, ref_ax), vec3<f32>(1.0, 0.0, 0.0));
	}
	if (scalar_rot != 0.0) {
		let b0 = cross(n, t);
		t = sm_safe_norm(t * cos(scalar_rot) + b0 * sin(scalar_rot), t);
	}
	if (has_flow > 0.5) {
		let fxy = flow_rg * 2.0 - vec2<f32>(1.0, 1.0);
		let fl2 = dot(fxy, fxy);
		if (fl2 > 1e-6) {
			let fd = fxy / sqrt(fl2);
			let b1 = cross(n, t);
			t = sm_safe_norm(t * fd.x + b1 * fd.y, t);
		}
	}
	return t;
}

fn sm_brdf_aniso(n: vec3<f32>, t_vec: vec3<f32>, v: vec3<f32>, l: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, aniso_strength: f32) -> vec3<f32> {
	let ndl = dot(n, l);
	let ndv_raw = dot(n, v);
	if (ndl <= 0.0 || ndv_raw <= 0.0) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let ndv = max(ndv_raw, 1e-4);
	let h_raw = v + l;
	let hl2 = dot(h_raw, h_raw);
	if (hl2 <= 1e-8) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let h = h_raw / sqrt(hl2);
	let ndh = max(dot(n, h), 0.0);
	let vdh = max(dot(v, h), 0.0);
	let a = roughness * roughness;
	let s = clamp(aniso_strength, -1.0, 1.0);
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
	let tdh = dot(t_vec, h);
	let bdh = dot(b_vec, h);
	let a2 = at * ab;
	let f_vec = vec3<f32>(ab * tdh, at * bdh, a2 * ndh);
	let w2 = a2 / max(dot(f_vec, f_vec), 1e-12);
	let pi = 3.14159265359;
	let d = a2 * w2 * w2 / pi;
	let gv = ndl * length(vec3<f32>(at * dot(t_vec, v), ab * dot(b_vec, v), ndv));
	let gl = ndv * length(vec3<f32>(at * dot(t_vec, l), ab * dot(b_vec, l), ndl));
	let vis = 0.5 / max(gv + gl, 1e-6);
	let f0 = mix(vec3<f32>(0.04, 0.04, 0.04), base_color, metallic);
	let f = f0 + (vec3<f32>(1.0, 1.0, 1.0) - f0) * sm_pow5(1.0 - vdh);
	return ((vec3<f32>(1.0, 1.0, 1.0) - f) * (1.0 - metallic) * base_color * (1.0 / pi) + f * (d * vis)) * ndl;
}
`)
	}

	// Vertex stage.
	sb.WriteString("struct SMSceneVin {\n\t@location(0) pos: vec3<f32>,\n\t@location(1) normal: vec3<f32>,\n\t@location(2) uv0: vec2<f32>,\n")
	nextLoc := 3
	if flags&render3d.SurfaceMapFlagVertexColors != 0 {
		fmt.Fprintf(&sb, "\t@location(%d) color: vec4<f32>,\n", nextLoc)
		nextLoc++
	}
	if flags&render3d.SurfaceMapFlagUV2 != 0 {
		fmt.Fprintf(&sb, "\t@location(%d) uv1: vec2<f32>,\n", nextLoc)
		nextLoc++
	}
	if flags&render3d.SurfaceMapFlagTangents != 0 {
		fmt.Fprintf(&sb, "\t@location(%d) tangent: vec4<f32>,\n", nextLoc)
	}
	sb.WriteString("}\n\nstruct SMSceneVout {\n\t@builtin(position) clip: vec4<f32>,\n\t@location(0) world_pos: vec3<f32>,\n\t@location(1) world_normal: vec3<f32>,\n\t@location(2) uv0: vec2<f32>,\n")
	outLoc := 3
	if flags&render3d.SurfaceMapFlagUV2 != 0 {
		fmt.Fprintf(&sb, "\t@location(%d) uv1: vec2<f32>,\n", outLoc)
		outLoc++
	}
	if flags&render3d.SurfaceMapFlagVertexColors != 0 {
		fmt.Fprintf(&sb, "\t@location(%d) color: vec4<f32>,\n", outLoc)
		outLoc++
	}
	if flags&render3d.SurfaceMapFlagTangents != 0 {
		fmt.Fprintf(&sb, "\t@location(%d) world_tangent: vec4<f32>,\n", outLoc)
	}
	sb.WriteString("}\n\n@vertex\nfn vs_main(in: SMSceneVin) -> SMSceneVout {\n\tvar out: SMSceneVout;\n\tvar local_pos = in.pos;\n")
	if flags&render3d.SurfaceMapFlagUV2 != 0 {
		sb.WriteString("\tlet v_uv1 = in.uv1;\n")
	} else {
		sb.WriteString("\tlet v_uv1 = in.uv0;\n")
	}
	if flags&render3d.SurfaceMapFlagDisplacement != 0 {
		sb.WriteString(`	let disp_uv = sm_select_uv(in.uv0, v_uv1, sm_draw.uv_rows[14], sm_draw.uv_rows[15]);
	let disp_h = textureSampleLevel(disp_tex, disp_samp, disp_uv, 0.0).r;
	let disp_nl2 = dot(in.normal, in.normal);
	if (disp_nl2 > 1e-12) {
		local_pos = local_pos + (in.normal / sqrt(disp_nl2)) * (disp_h * sm_draw.surface_params.y + sm_draw.surface_params.z);
	}
`)
	}
	sb.WriteString("\tlet world = sm_draw.model * vec4<f32>(local_pos, 1.0);\n\tout.clip = apply_depth_layer(camera.view_proj * world, camera.proj, bitcast<f32>(sm_draw.layer_meta.y));\n\tout.world_pos = world.xyz;\n\tout.world_normal = (sm_draw.normal_matrix * vec4<f32>(in.normal, 0.0)).xyz;\n\tout.uv0 = in.uv0;\n")
	if flags&render3d.SurfaceMapFlagUV2 != 0 {
		sb.WriteString("\tout.uv1 = in.uv1;\n")
	}
	if flags&render3d.SurfaceMapFlagVertexColors != 0 {
		sb.WriteString("\tout.color = in.color;\n")
	}
	if flags&render3d.SurfaceMapFlagTangents != 0 {
		sb.WriteString(`	let sm_m0 = sm_draw.model[0].xyz;
	let sm_m1 = sm_draw.model[1].xyz;
	let sm_m2 = sm_draw.model[2].xyz;
	let sm_det_sign = select(1.0, -1.0, dot(cross(sm_m0, sm_m1), sm_m2) < 0.0);
	out.world_tangent = vec4<f32>((sm_draw.model * vec4<f32>(in.tangent.xyz, 0.0)).xyz, in.tangent.w * sm_det_sign);
`)
	}
	sb.WriteString("\treturn out;\n}\n")

	// Fragment stage.
	sb.WriteString(`
@fragment
fn fs_main(in: SMSceneVout, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {
`)
	if flags&render3d.SurfaceMapFlagUV2 != 0 {
		sb.WriteString("\tlet uv1 = in.uv1;\n")
	} else {
		sb.WriteString("\tlet uv1 = in.uv0;\n")
	}
	sb.WriteString(`	let bc_uv = sm_select_uv(in.uv0, uv1, sm_draw.uv_rows[0], sm_draw.uv_rows[1]);
	let mr_uv = sm_select_uv(in.uv0, uv1, sm_draw.uv_rows[2], sm_draw.uv_rows[3]);
	let norm_uv = sm_select_uv(in.uv0, uv1, sm_draw.uv_rows[4], sm_draw.uv_rows[5]);
	let occ_uv = sm_select_uv(in.uv0, uv1, sm_draw.uv_rows[6], sm_draw.uv_rows[7]);
	let emis_uv = sm_select_uv(in.uv0, uv1, sm_draw.uv_rows[8], sm_draw.uv_rows[9]);

	let base_texel = textureSample(base_tex, base_samp, bc_uv);
	let mr_texel = textureSample(mr_tex, mr_samp, mr_uv);
	let norm_texel = textureSample(norm_tex, norm_samp, norm_uv);
	let occ_texel = textureSample(occ_tex, occ_samp, occ_uv);
	let emis_texel = textureSample(emis_tex, emis_samp, emis_uv);

	let dp1 = dpdx(in.world_pos);
	let dp2 = dpdy(in.world_pos);
	// The normal map's tangents follow its UV set before the transform, as on the standard pipelines.
	let norm_raw = select(in.uv0, uv1, sm_draw.uv_rows[4].w > 0.5);
	let duv1 = dpdx(norm_raw);
	let duv2 = dpdy(norm_raw);
`)
	if flags&render3d.SurfaceMapFlagAlphaMap != 0 {
		sb.WriteString(`	let alpha_uv = sm_select_uv(in.uv0, uv1, sm_draw.uv_rows[10], sm_draw.uv_rows[11]);
	let alpha_map_val = textureSample(alpha_tex, alpha_samp, alpha_uv).r;
`)
	}
	if flags&render3d.SurfaceMapFlagBumpMap != 0 {
		sb.WriteString(`	let bump_uv = sm_select_uv(in.uv0, uv1, sm_draw.uv_rows[12], sm_draw.uv_rows[13]);
	let bump_duvx = dpdx(bump_uv);
	let bump_duvy = dpdy(bump_uv);
	let bump_h0 = textureSample(bump_tex, bump_samp, bump_uv).r;
	let bump_dhdx = textureSample(bump_tex, bump_samp, bump_uv + bump_duvx).r - bump_h0;
	let bump_dhdy = textureSample(bump_tex, bump_samp, bump_uv + bump_duvy).r - bump_h0;
`)
	}
	if flags&render3d.SurfaceMapFlagDetail != 0 {
		sb.WriteString(`	let detail_uv = sm_select_uv(in.uv0, uv1, sm_draw.uv_rows[16], sm_draw.uv_rows[17]);
	let detail_alb = textureSample(detail_albedo_tex, detail_albedo_samp, detail_uv).rgb;
	let detail_nrm = textureSample(detail_normal_tex, detail_normal_samp, detail_uv).xyz;
	let detail_msk = textureSample(detail_mask_tex, detail_mask_samp, in.uv0).r;
	let d_duv1 = dpdx(detail_uv);
	let d_duv2 = dpdy(detail_uv);
`)
	}
	if flags&render3d.SurfaceMapFlagFlowMap != 0 {
		sb.WriteString(`	let flow_uv = sm_select_uv(in.uv0, uv1, sm_draw.uv_rows[18], sm_draw.uv_rows[19]);
	let flow_rg = textureSample(flow_tex, flow_samp, flow_uv).rg;
`)
	}

	if flags&render3d.SurfaceMapFlagVertexColors != 0 {
		sb.WriteString("\tvar base = sm_draw.base_color * base_texel * in.color;\n")
	} else {
		sb.WriteString("\tvar base = sm_draw.base_color * base_texel;\n")
	}
	if flags&render3d.SurfaceMapFlagAlphaMap != 0 {
		sb.WriteString("\tbase.a = clamp(base.a * alpha_map_val, 0.0, 1.0);\n")
	}
	sb.WriteString(`	if (sm_draw.flags.x > 0.5 && sm_draw.flags.x < 1.5 && base.a < sm_draw.pbr_params.w) {
		discard;
	}
`)
	if flags&render3d.SurfaceMapFlagDetail != 0 {
		sb.WriteString(`	var detail_mask = 1.0;
	if (sm_draw.feature_flags.z > 0.5) {
		detail_mask = clamp(detail_msk, 0.0, 1.0);
	}
	if (sm_draw.feature_flags.x > 0.5) {
		base = vec4<f32>(sm_blend_detail_albedo(base.rgb, detail_alb, detail_mask, sm_draw.aniso_detail.z), base.a);
	}
`)
	}

	sb.WriteString(`	var emissive = sm_draw.emissive_normal.rgb;
	if (sm_draw.flags.w > 0.5) {
		emissive = emissive * emis_texel.rgb;
	}
	var lit = base.rgb + emissive;
	if (sm_draw.env_params.z < 0.5) {
		let raw_geom_n = sm_safe_norm(in.world_normal, vec3<f32>(0.0, 1.0, 0.0));
		var geom_n = raw_geom_n;
		if (sm_draw.flags.y > 0.5 && !front_facing) {
			geom_n = -geom_n;
		}
`)
	if flags&render3d.SurfaceMapFlagTangents != 0 {
		sb.WriteString(`		var t_vec = sm_cotan_t(geom_n, dp1, dp2, duv1, duv2);
		var b_vec = sm_cotan_b(geom_n, t_vec, dp1, dp2, duv1, duv2);
		var norm_t = t_vec;
		var norm_b = b_vec;
		let vt = in.world_tangent.xyz - raw_geom_n * dot(raw_geom_n, in.world_tangent.xyz);
		if (dot(vt, vt) > 1e-10) {
			var t0 = normalize(vt);
			var b0 = cross(raw_geom_n, t0) * select(1.0, -1.0, in.world_tangent.w < 0.0);
			if (sm_draw.flags.y > 0.5 && !front_facing) {
				t0 = -t0;
				b0 = -b0;
			}
			t_vec = t0;
			b_vec = b0;
			norm_t = t0;
			norm_b = b0;
		}
`)
	} else {
		sb.WriteString(`		var t_vec = sm_cotan_t(geom_n, dp1, dp2, duv1, duv2);
		var b_vec = sm_cotan_b(geom_n, t_vec, dp1, dp2, duv1, duv2);
		var norm_t = t_vec;
		var norm_b = b_vec;
`)
	}
	sb.WriteString(`		norm_t = norm_t * sm_u_sign(sm_draw.uv_rows[5].w);
		norm_b = norm_b * sm_v_sign(sm_draw.uv_rows[5].w);
		var n_ts = vec3<f32>(0.0, 0.0, 1.0);
		var has_ts_n = false;
		if (sm_draw.flags.z > 0.5) {
			let nu = norm_texel.xyz * 2.0 - vec3<f32>(1.0, 1.0, 1.0);
			n_ts = sm_safe_norm(vec3<f32>(nu.x * sm_draw.emissive_normal.w, nu.y * sm_draw.emissive_normal.w, nu.z), vec3<f32>(0.0, 0.0, 1.0));
			has_ts_n = true;
		}
`)
	if flags&render3d.SurfaceMapFlagDetail != 0 {
		sb.WriteString(`		if (sm_draw.feature_flags.y > 0.5) {
			let du = detail_nrm * 2.0 - vec3<f32>(1.0, 1.0, 1.0);
			let ds = sm_draw.surface_params.w * detail_mask;
			let dn_ts = sm_safe_norm(vec3<f32>(du.x * ds, du.y * ds, max(du.z, 1e-4)), vec3<f32>(0.0, 0.0, 1.0));
			if (!has_ts_n) {
				let det_t = sm_cotan_t(geom_n, dp1, dp2, d_duv1, d_duv2);
				let det_b = sm_cotan_b(geom_n, det_t, dp1, dp2, d_duv1, d_duv2);
				norm_t = det_t;
				norm_b = det_b;
			}
			n_ts = sm_blend_rnm(n_ts, dn_ts);
			has_ts_n = true;
		}
`)
	}
	sb.WriteString(`		var n = geom_n;
		if (has_ts_n) {
			n = sm_safe_norm(norm_t * n_ts.x + norm_b * n_ts.y + geom_n * n_ts.z, geom_n);
		}
`)
	if flags&render3d.SurfaceMapFlagBumpMap != 0 {
		sb.WriteString(`		if (sm_draw.ibl_params.w > 0.5) {
			n = sm_perturb_bump(n, dp1, dp2, bump_dhdx, bump_dhdy, sm_draw.surface_params.x);
		}
`)
	}
	sb.WriteString(`		let metallic = clamp(sm_draw.pbr_params.x * mr_texel.b, 0.0, 1.0);
		let roughness = clamp(sm_draw.pbr_params.y * mr_texel.g, 0.045, 1.0);
		let ao = mix(1.0, occ_texel.r, sm_draw.pbr_params.z);
		let v = sm_safe_norm(camera.eye.xyz - in.world_pos * camera.eye.w, vec3<f32>(0.0, 0.0, 1.0));
`)
	if flags&(render3d.SurfaceMapFlagAnisotropy|render3d.SurfaceMapFlagFlowMap) != 0 {
		if flags&render3d.SurfaceMapFlagFlowMap != 0 {
			sb.WriteString("\t\tlet aniso_t = sm_aniso_tangent(n, t_vec, sm_draw.aniso_detail.y, flow_rg, sm_draw.feature_flags.w);\n")
		} else {
			sb.WriteString("\t\tlet aniso_t = sm_aniso_tangent(n, t_vec, sm_draw.aniso_detail.y, vec2<f32>(1.0, 0.5), 0.0);\n")
		}
	}

	// Direct lighting loop over LightRigUniform (ambient + directional + point + spot).
	brdfCall := "sm_brdf_iso(n, v, l, base.rgb, metallic, roughness)"
	if flags&(render3d.SurfaceMapFlagAnisotropy|render3d.SurfaceMapFlagFlowMap) != 0 {
		brdfCall = "select(sm_brdf_iso(n, v, l, base.rgb, metallic, roughness), sm_brdf_aniso(n, aniso_t, v, l, base.rgb, metallic, roughness, sm_draw.aniso_detail.x), abs(sm_draw.aniso_detail.x) > 0.0)"
	}

	fmt.Fprintf(&sb, `		let draw_layer = sm_draw.layer_meta.x;
		lit = lights.ambient.rgb * base.rgb * ao + emissive;
		let dir_count = min(lights.counts.x, 4u);
		for (var i: u32 = 0u; i < dir_count; i = i + 1u) {
			if (!sm_light_mask_matches(sm_light_mask_u32(lights.dir_masks, i), draw_layer)) {
				continue;
			}
			let l = sm_safe_norm(lights.directional[i].to_light.xyz, vec3<f32>(0.0, 1.0, 0.0));
			lit = lit + %s * lights.directional[i].color.rgb;
		}
		let pt_count = min(lights.counts.y, 16u);
		for (var i: u32 = 0u; i < pt_count; i = i + 1u) {
			if (!sm_light_mask_matches(sm_light_mask_u32(lights.point_masks[i / 4u], i %% 4u), draw_layer)) {
				continue;
			}
			let to_p = lights.point[i].position_range.xyz - in.world_pos;
			let d2 = dot(to_p, to_p);
			let l = sm_safe_norm(to_p, vec3<f32>(0.0, 1.0, 0.0));
			let att = sm_pt_atten(d2, lights.point[i].position_range.w);
			lit = lit + %s * lights.point[i].color.rgb * att;
		}
		let sp_count = min(lights.counts.z, 8u);
		for (var i: u32 = 0u; i < sp_count; i = i + 1u) {
			if (!sm_light_mask_matches(sm_light_mask_u32(lights.spot_masks[i / 4u], i %% 4u), draw_layer)) {
				continue;
			}
			let to_s = lights.spot[i].position_range.xyz - in.world_pos;
			let d2 = dot(to_s, to_s);
			let l = sm_safe_norm(to_s, vec3<f32>(0.0, 1.0, 0.0));
			let att = sm_pt_atten(d2, lights.spot[i].position_range.w) * sm_spot_atten(lights.spot[i].direction_scale.xyz, l, lights.spot[i].direction_scale.w, lights.spot[i].color_offset.w);
			lit = lit + %s * lights.spot[i].color_offset.rgb * att;
		}
		// Image-based lighting: per-material EnvMap override or scene IBL cubemap + SH.
		if (sm_draw.env_params.w > 0.5) {
			let ndv = max(dot(n, v), 1e-4);
			let f0 = mix(vec3<f32>(0.04, 0.04, 0.04), base.rgb, metallic);
			let f_max = max(vec3<f32>(1.0 - roughness, 1.0 - roughness, 1.0 - roughness), f0);
			let f_amb = f0 + (f_max - f0) * sm_pow5(1.0 - ndv);
			let r_dir = sm_quat_rotate(sm_draw.env_rot_quat, reflect(-v, n));
			let d_dir = sm_quat_rotate(sm_draw.env_rot_quat, n);
			let spec_c = textureSampleLevel(env_cube, env_samp, r_dir, roughness * sm_draw.env_params.x).rgb;
			let diff_c = textureSampleLevel(env_cube, env_samp, d_dir, sm_draw.env_params.x).rgb;
			let brdf = sm_env_brdf_approx(f0, roughness, ndv);
			let k_d = (vec3<f32>(1.0, 1.0, 1.0) - f_amb) * (1.0 - metallic);
			lit = lit + (k_d * base.rgb * diff_c + spec_c * brdf) * (sm_draw.aniso_detail.w * ao);
		} else if (sm_draw.ibl_params.x > 0.0) {
			let ndv = max(dot(n, v), 1e-4);
			let f0 = mix(vec3<f32>(0.04, 0.04, 0.04), base.rgb, metallic);
			let f_max = max(vec3<f32>(1.0 - roughness, 1.0 - roughness, 1.0 - roughness), f0);
			let f_amb = f0 + (f_max - f0) * sm_pow5(1.0 - ndv);
			let k_d = (vec3<f32>(1.0, 1.0, 1.0) - f_amb) * (1.0 - metallic);
			let diff = k_d * base.rgb * (sm_eval_sh(n) * 0.31830989);
			let r_dir = reflect(-v, n);
			let spec_c = textureSampleLevel(env_cube, env_samp, r_dir, roughness * sm_draw.env_params.x).rgb * sm_draw.ibl_params.y;
			let brdf = sm_env_brdf_approx(f0, roughness, ndv);
			lit = lit + (diff + spec_c * brdf) * (ao * sm_draw.ibl_params.x);
		}
	}
	let fogged = apply_fog(lit, fog_camera_pos(in.world_pos), in.world_pos, fog);
	var out_rgb = fogged;
	if (sm_draw.env_params.y < 0.5) {
		out_rgb = scene_tonemap_srgb(fogged, scene_env.params.x, scene_env.params.y);
	} else if (sm_draw.env_params.y < 1.5) {
		out_rgb = scene_tonemap_display(fogged, scene_env.params.x, scene_env.params.y);
	}
	var out_alpha = 1.0;
	if (sm_draw.flags.x > 1.5) {
		out_alpha = base.a;
	}
	return vec4<f32>(out_rgb, out_alpha);
}
`, brdfCall, brdfCall, brdfCall)

	return sb.String()
}

type surfaceMapSceneKey struct {
	envTex  *gpu.Texture
	envSamp *gpu.Sampler
}

type surfaceMapPipeVariantKey struct {
	flags       render3d.SurfaceMapFeatureFlags
	colorFmt    gpu.TextureFormat
	sampleCount int
	alphaMode   render3d.AlphaMode
	blend       MaterialBlend
	doubleSided bool
	cullFront   bool
	depthWrite  bool
	noDepthTest bool
	mirrored    bool
}

type surfaceMapTexSlot struct {
	src     *Texture
	tex     *sharedTexture
	sampler *sharedSampler
}

type surfaceMapPartGPU struct {
	flags        render3d.SurfaceMapFeatureFlags
	slotOffset   uint64
	ringGen      uint64
	sceneBG      *gpu.BindGroup
	matBG        *gpu.BindGroup
	extraBG      *gpu.BindGroup
	uv2Buf       *gpu.Buffer
	tangentBuf   *gpu.Buffer
	normalTex    surfaceMapTexSlot
	alphaTex     surfaceMapTexSlot
	bumpTex      surfaceMapTexSlot
	dispTex      surfaceMapTexSlot
	detailAlbTex surfaceMapTexSlot
	detailNrmTex surfaceMapTexSlot
	detailMskTex surfaceMapTexSlot
	flowTex      surfaceMapTexSlot
	matSlot      uint32
	matGroup     *gpu.BindGroup
	extraKey     render3d.SurfaceMapFeatureFlags
}

type surfaceMapRetiredItem struct {
	scope *core.Scope
	buf   *gpu.Buffer
	bgs   []*gpu.BindGroup
}

type surfaceMapRendererState struct {
	baseScope    *core.Scope
	bgScope      *core.Scope
	align        uint64
	stride       uint64
	ringScope    *core.Scope
	ringBuf      *gpu.Buffer
	ringCap      int
	ringNext     int
	ringGen      uint64
	frameStarted bool

	flatNormal   *render3d.GPUTexture
	blackSRGB    *render3d.GPUTexture
	sceneLayout  *gpu.BindGroupLayout
	matLayout    *gpu.BindGroupLayout
	extraLayouts map[render3d.SurfaceMapFeatureFlags]*gpu.BindGroupLayout
	pipes        map[surfaceMapPipeVariantKey]*gpu.Pipeline
	sceneBGs     map[surfaceMapSceneKey]*gpu.BindGroup
	uv2Bufs      map[*sharedMesh]*gpu.Buffer
	tangentBufs  map[*sharedMesh]*gpu.Buffer
	parts        map[*Part]*surfaceMapPartGPU
	retired      []surfaceMapRetiredItem
	scratch      [sceneSurfaceUniformSize]byte
}

func (r *Renderer) ensureSurfaceMapState() (*surfaceMapRendererState, error) {
	if r.surfaceMaps != nil {
		return r.surfaceMaps, nil
	}
	if r.dev == nil || r.dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "scenemodel: nil or lost device"}
	}
	if r.cx != nil && r.cx.Disposed() {
		return nil, errors.New("scenemodel: scope is disposed")
	}
	align := uint64(r.dev.Limits().MinUniformBufferAlignment)
	if align < 256 {
		align = 256
	}
	stride := ((uint64(sceneSurfaceUniformSize) + align - 1) / align) * align

	var baseScope *core.Scope
	if r.cx != nil && !r.cx.Disposed() {
		r.cx.Run(func() {
			baseScope = r.cx.Child()
		})
	}
	st := &surfaceMapRendererState{
		baseScope:    baseScope,
		align:        align,
		stride:       stride,
		extraLayouts: make(map[render3d.SurfaceMapFeatureFlags]*gpu.BindGroupLayout),
		pipes:        make(map[surfaceMapPipeVariantKey]*gpu.Pipeline),
		sceneBGs:     make(map[surfaceMapSceneKey]*gpu.BindGroup),
		uv2Bufs:      make(map[*sharedMesh]*gpu.Buffer),
		tangentBufs:  make(map[*sharedMesh]*gpu.Buffer),
		parts:        make(map[*Part]*surfaceMapPartGPU),
	}
	runScope := func(sc *core.Scope, fn func()) {
		if sc != nil {
			sc.Run(fn)
		} else {
			fn()
		}
	}
	var err error
	runScope(baseScope, func() {
		if baseScope != nil {
			st.bgScope = baseScope.Child()
		}
		st.flatNormal, err = render3d.UploadTexturePixels(baseScope, r.dev, render3d.PixelBuffer{
			Width: 1, Height: 1, Format: gpu.FormatRGBA8Unorm, Pixels: []byte{128, 128, 255, 255},
		}, render3d.TextureUpload{Label: r.label + ".sm.flat_normal", Retained: r.opts.Retained})
		if err != nil {
			return
		}
		st.blackSRGB, err = render3d.UploadTexturePixels(baseScope, r.dev, render3d.PixelBuffer{
			Width: 1, Height: 1, Format: gpu.FormatRGBA8UnormSRGB, Pixels: []byte{0, 0, 0, 255},
		}, render3d.TextureUpload{Label: r.label + ".sm.black", SRGB: true, Retained: r.opts.Retained})
		if err != nil {
			return
		}
		st.sceneLayout, err = r.dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label:    r.label + ".sm.scene.layout",
			Retained: r.opts.Retained,
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
				{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
		})
		if err != nil {
			return
		}
		st.matLayout, err = r.dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label:    r.label + ".sm.mat.layout",
			Retained: r.opts.Retained,
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				{Binding: 5, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 6, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				{Binding: 7, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 8, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				{Binding: 9, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 10, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
		})
	})
	if err != nil {
		r.surfaceMaps = st
		_ = r.closeSurfaceMaps()
		return nil, err
	}
	r.surfaceMaps = st
	if err := r.allocSurfaceMapRing(sceneSurfaceDefaultRingCap); err != nil {
		_ = r.closeSurfaceMaps()
		return nil, err
	}
	return st, nil
}

func (r *Renderer) allocSurfaceMapRing(slots int) error {
	st := r.surfaceMaps
	var sc *core.Scope
	if st.baseScope != nil {
		st.baseScope.Run(func() {
			sc = st.baseScope.Child()
		})
	}
	var (
		buf *gpu.Buffer
		err error
	)
	create := func() {
		buf, err = r.dev.CreateBuffer(sc, gpu.BufferDesc{
			Label:    r.label + ".sm.uniform.ring",
			Size:     uint64(slots) * st.stride,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: r.opts.Retained,
		})
	}
	if sc != nil {
		sc.Run(create)
	} else {
		create()
	}
	if err != nil {
		if sc != nil {
			sc.Dispose()
		}
		return err
	}
	// Retire the previous ring buffer without invalidating matBGs already prepared
	// for earlier parts in the current frame; those parts continue referencing the
	// retired ring at their written slotOffset until BeginFrame() or Close().
	if st.ringBuf != nil {
		st.retired = append(st.retired, surfaceMapRetiredItem{
			scope: st.ringScope,
			buf:   st.ringBuf,
		})
	}
	st.ringScope = sc
	st.ringBuf = buf
	st.ringCap = slots
	st.ringNext = 0
	st.ringGen++
	return nil
}

func (r *Renderer) flushRetiredSurfaceMaps() error {
	st := r.surfaceMaps
	if st == nil {
		return nil
	}
	var err error
	// Close any part matBGs still referencing retired ring generations before closing the retired buffers.
	for _, sp := range st.parts {
		if sp != nil && sp.matBG != nil && sp.ringGen != st.ringGen {
			err = errors.Join(err, sp.matBG.Close())
			sp.matBG = nil
		}
	}
	for i := range st.retired {
		item := &st.retired[i]
		for _, bg := range item.bgs {
			if bg != nil {
				err = errors.Join(err, bg.Close())
			}
		}
		if item.buf != nil {
			err = errors.Join(err, item.buf.Close())
		}
		if item.scope != nil {
			item.scope.Dispose()
		}
		*item = surfaceMapRetiredItem{}
	}
	st.retired = st.retired[:0]
	return err
}

func (r *Renderer) beginSurfaceMapsFrame() {
	if r == nil || r.surfaceMaps == nil {
		return
	}
	st := r.surfaceMaps
	st.frameStarted = true
	_ = r.flushRetiredSurfaceMaps()
	for k, bg := range st.sceneBGs {
		if bg == nil || !bg.Valid() {
			delete(st.sceneBGs, k)
		}
	}
	st.ringNext = 0
}

func (r *Renderer) releaseSurfaceMapPart(p *Part) {
	if r == nil || r.surfaceMaps == nil || p == nil {
		return
	}
	st := r.surfaceMaps
	sp, ok := st.parts[p]
	if !ok {
		return
	}
	delete(st.parts, p)
	r.releaseSurfaceMapPartTextures(sp)
	if sp.matBG != nil {
		_ = sp.matBG.Close()
		sp.matBG = nil
	}
	if sp.extraBG != nil {
		_ = sp.extraBG.Close()
		sp.extraBG = nil
	}
}

func (r *Renderer) releaseSurfaceMapMesh(sm *sharedMesh) {
	if r == nil || r.surfaceMaps == nil || sm == nil {
		return
	}
	st := r.surfaceMaps
	if buf, ok := st.uv2Bufs[sm]; ok {
		if buf != nil {
			_ = buf.Close()
		}
		delete(st.uv2Bufs, sm)
	}
	if buf, ok := st.tangentBufs[sm]; ok {
		if buf != nil {
			_ = buf.Close()
		}
		delete(st.tangentBufs, sm)
	}
}

func (r *Renderer) closeSurfaceMaps() error {
	if r == nil || r.surfaceMaps == nil {
		return nil
	}
	st := r.surfaceMaps
	r.surfaceMaps = nil
	var err error
	for p, sp := range st.parts {
		r.releaseSurfaceMapPartTextures(sp)
		if sp.matBG != nil {
			err = errors.Join(err, sp.matBG.Close())
		}
		if sp.extraBG != nil {
			err = errors.Join(err, sp.extraBG.Close())
		}
		delete(st.parts, p)
	}
	for i := range st.retired {
		item := &st.retired[i]
		for _, bg := range item.bgs {
			if bg != nil {
				err = errors.Join(err, bg.Close())
			}
		}
		if item.buf != nil {
			err = errors.Join(err, item.buf.Close())
		}
		if item.scope != nil {
			item.scope.Dispose()
		}
	}
	st.retired = nil
	for k, bg := range st.sceneBGs {
		if bg != nil {
			err = errors.Join(err, bg.Close())
		}
		delete(st.sceneBGs, k)
	}
	for k, buf := range st.uv2Bufs {
		if buf != nil {
			err = errors.Join(err, buf.Close())
		}
		delete(st.uv2Bufs, k)
	}
	for k, buf := range st.tangentBufs {
		if buf != nil {
			err = errors.Join(err, buf.Close())
		}
		delete(st.tangentBufs, k)
	}
	if st.bgScope != nil {
		st.bgScope.Dispose()
	}
	if st.ringBuf != nil {
		err = errors.Join(err, st.ringBuf.Close())
	}
	if st.ringScope != nil {
		st.ringScope.Dispose()
	}
	for k, pipe := range st.pipes {
		if pipe != nil {
			err = errors.Join(err, pipe.Close())
		}
		delete(st.pipes, k)
	}
	for k, l := range st.extraLayouts {
		if l != nil {
			err = errors.Join(err, l.Close())
		}
		delete(st.extraLayouts, k)
	}
	if st.matLayout != nil {
		err = errors.Join(err, st.matLayout.Close())
	}
	if st.sceneLayout != nil {
		err = errors.Join(err, st.sceneLayout.Close())
	}
	if st.flatNormal != nil {
		err = errors.Join(err, st.flatNormal.Close())
	}
	if st.blackSRGB != nil {
		err = errors.Join(err, st.blackSRGB.Close())
	}
	if st.baseScope != nil {
		st.baseScope.Dispose()
	}
	return err
}

func (r *Renderer) releaseSurfaceMapSlot(slot *surfaceMapTexSlot) {
	if slot.tex != nil {
		r.releaseTexture(slot.tex)
		slot.tex = nil
	}
	if slot.sampler != nil {
		r.releaseSampler(slot.sampler)
		slot.sampler = nil
	}
	slot.src = nil
}

func (r *Renderer) releaseSurfaceMapPartTextures(sp *surfaceMapPartGPU) {
	r.releaseSurfaceMapSlot(&sp.normalTex)
	r.releaseSurfaceMapSlot(&sp.alphaTex)
	r.releaseSurfaceMapSlot(&sp.bumpTex)
	r.releaseSurfaceMapSlot(&sp.dispTex)
	r.releaseSurfaceMapSlot(&sp.detailAlbTex)
	r.releaseSurfaceMapSlot(&sp.detailNrmTex)
	r.releaseSurfaceMapSlot(&sp.detailMskTex)
	r.releaseSurfaceMapSlot(&sp.flowTex)
}

func (r *Renderer) syncSurfaceMapTexSlot(obj string, slot *surfaceMapTexSlot, desired *Texture, srgb bool) (changed bool, err error) {
	if slot.src == desired {
		return false, nil
	}
	r.releaseSurfaceMapSlot(slot)
	if desired == nil {
		return true, nil
	}
	st, ss, err := r.acquireMaterialTexture(obj, desired, srgb, 0, false)
	if err != nil {
		return false, err
	}
	slot.src = desired
	slot.tex = st
	slot.sampler = ss
	return true, nil
}

func (r *Renderer) surfaceMapExtraLayoutFor(extraKey render3d.SurfaceMapFeatureFlags) (*gpu.BindGroupLayout, error) {
	st := r.surfaceMaps
	if extraKey == 0 {
		return nil, nil
	}
	if l, ok := st.extraLayouts[extraKey]; ok && l != nil && l.Valid() {
		return l, nil
	}
	var entries []gpu.BindGroupLayoutEntry
	bind := uint32(0)
	addPair := func(vis gpu.ShaderStageFlags) {
		entries = append(entries,
			gpu.BindGroupLayoutEntry{Binding: bind, Visibility: vis, Type: gpu.BindingTexture},
			gpu.BindGroupLayoutEntry{Binding: bind + 1, Visibility: vis, Type: gpu.BindingSampler},
		)
		bind += 2
	}
	if extraKey&render3d.SurfaceMapFlagAlphaMap != 0 {
		addPair(gpu.StageFragment)
	}
	if extraKey&render3d.SurfaceMapFlagBumpMap != 0 {
		addPair(gpu.StageFragment)
	}
	if extraKey&render3d.SurfaceMapFlagDisplacement != 0 {
		addPair(gpu.StageVertex)
	}
	if extraKey&render3d.SurfaceMapFlagDetail != 0 {
		addPair(gpu.StageFragment)
		addPair(gpu.StageFragment)
		addPair(gpu.StageFragment)
	}
	if extraKey&render3d.SurfaceMapFlagFlowMap != 0 {
		addPair(gpu.StageFragment)
	}
	var (
		layout *gpu.BindGroupLayout
		err    error
	)
	create := func() {
		layout, err = r.dev.CreateBindGroupLayoutDesc(st.baseScope, gpu.BindGroupLayoutDesc{
			Label:    fmt.Sprintf("%s.sm.extra.layout.%x", r.label, uint32(extraKey)),
			Entries:  entries,
			Retained: r.opts.Retained,
		})
	}
	if st.baseScope != nil {
		st.baseScope.Run(create)
	} else {
		create()
	}
	if err != nil {
		return nil, err
	}
	st.extraLayouts[extraKey] = layout
	return layout, nil
}

func (r *Renderer) surfaceMapSceneBGFor(envCube *render3d.GPUCubemap) (*gpu.BindGroup, error) {
	st := r.surfaceMaps
	cube := r.dummyCube
	if envCube != nil && envCube.Valid() {
		cube = envCube
	}
	key := surfaceMapSceneKey{envTex: cube.Texture(), envSamp: cube.Sampler()}
	if bg, ok := st.sceneBGs[key]; ok && bg != nil && bg.Valid() {
		return bg, nil
	}
	var (
		bg  *gpu.BindGroup
		err error
	)
	create := func() {
		bg, err = r.dev.CreateBindGroupDesc(st.bgScope, gpu.BindGroupDesc{
			Label:  r.label + ".sm.scene.bg",
			Layout: st.sceneLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: r.clustered.RigBuffer(), Size: render3d.LightUniformSize},
				{Binding: 1, Buffer: r.fogBuf, Size: render3d.FogUniformSize},
				{Binding: 2, Buffer: r.envBuf, Size: r.envUniformSize()},
				{Binding: 3, Texture: key.envTex},
				{Binding: 4, Sampler: key.envSamp},
			},
		})
	}
	if st.bgScope != nil {
		st.bgScope.Run(create)
	} else {
		create()
	}
	if err != nil {
		return nil, err
	}
	st.sceneBGs[key] = bg
	return bg, nil
}

func (r *Renderer) surfaceMapPipelineFor(key surfaceMapPipeVariantKey) (*gpu.Pipeline, error) {
	st := r.surfaceMaps
	if p, ok := st.pipes[key]; ok && p != nil && p.Valid() {
		return p, nil
	}
	src := sceneSurfaceMapWGSL(key.flags)
	if len(src) >= sceneSurfaceMaxWGSLBytes {
		return nil, fmt.Errorf("scenemodel: surface maps WGSL (%d bytes) exceeds %d-byte limit", len(src), sceneSurfaceMaxWGSLBytes)
	}
	mod, err := compileCachedWGSL(src)
	if err != nil {
		return nil, fmt.Errorf("scenemodel: surface maps shader: %w", err)
	}
	layouts := []*gpu.BindGroupLayout{r.cam.Layout(), st.sceneLayout, st.matLayout}
	if ek := sceneSurfaceExtraKey(key.flags); ek != 0 {
		el, err := r.surfaceMapExtraLayoutFor(ek)
		if err != nil {
			return nil, err
		}
		layouts = append(layouts, el)
	}

	vbs := make([]gpu.VertexBufferLayout, 0, 3)
	nextLoc := uint32(3)
	if key.flags&render3d.SurfaceMapFlagVertexColors != 0 {
		vbs = append(vbs, render3d.ColoredVertexLayout())
		nextLoc = 4
	} else {
		vbs = append(vbs, render3d.MeshVertexLayout())
	}
	if key.flags&render3d.SurfaceMapFlagUV2 != 0 {
		vbs = append(vbs, render3d.UV2VertexLayout(nextLoc))
		nextLoc++
	}
	if key.flags&render3d.SurfaceMapFlagTangents != 0 {
		vbs = append(vbs, render3d.TangentVertexLayout(nextLoc))
	}

	target := gpu.ColorTargetState{Format: key.colorFmt, WriteMask: gpu.ColorWriteAll}
	if key.alphaMode == render3d.AlphaBlend {
		if bs := key.blend.blendState(); bs != nil {
			target.Blend = bs
		} else {
			target.Blend = gpu.BlendAlpha()
		}
	}
	cull := gpu.CullBack
	if key.doubleSided {
		cull = gpu.CullNone
	} else if key.cullFront {
		cull = gpu.CullFront
	}
	front := gpu.FrontCCW
	if key.mirrored {
		front = gpu.FrontCW
	}
	depthFmt := r.opts.DepthFormat
	if depthFmt == gpu.FormatUndefined {
		depthFmt = gpu.FormatDepth24Plus
	}
	var ds *gpu.DepthStencilState
	if key.noDepthTest {
		ds = &gpu.DepthStencilState{
			Format:       depthFmt,
			DepthWrite:   key.depthWrite,
			DepthCompare: gpu.CompareAlways,
		}
	} else {
		ds = render3d.DepthStencilState(depthFmt, key.depthWrite, false)
	}
	desc := gpu.PipelineDesc{
		Label:         fmt.Sprintf("%s.sm.pipe.%x.%s", r.label, uint32(key.flags), key.alphaMode.String()),
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Layouts:       layouts,
		VertexBuffers: vbs,
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: front, CullMode: cull},
		Targets:       []gpu.ColorTargetState{target},
		DepthStencil:  ds,
		SampleCount:   render3d.ClampSampleCount(r.dev, key.sampleCount),
		Retained:      r.opts.Retained,
	}
	var pipe *gpu.Pipeline
	create := func() {
		pipe, err = r.dev.CreatePipeline(st.baseScope, desc)
	}
	if st.baseScope != nil {
		st.baseScope.Run(create)
	} else {
		create()
	}
	if err != nil {
		return nil, err
	}
	st.pipes[key] = pipe
	return pipe, nil
}

func (r *Renderer) syncSurfaceMapPart(pr *partRecord, rd render3d.ResolvedDraw, world math3d.Mat4, u *render3d.PBRDrawUniform, pu *render3d.ProbeIBLUniform, skyCube *render3d.GPUCubemap, writeGPU bool) error {
	if r == nil || r.dev == nil || r.dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "scenemodel: nil or lost device"}
	}
	if r.cx != nil && r.cx.Disposed() {
		return errors.New("scenemodel: scope is disposed")
	}
	if rd.InvertDither {
		// Secondary LOD cross-fade draws share the part's primary surface-map state; skip to match lightmaps and avoid overwriting primary state.
		return nil
	}
	if pr == nil || pr.part == nil || int(rd.MaterialID) >= len(r.materials) || int(rd.MeshID) >= len(r.meshes) {
		return nil
	}
	sm := r.materials[rd.MaterialID]
	mesh := r.meshes[rd.MeshID]
	if sm == nil || sm.state != resReady || mesh == nil || mesh.state != resReady {
		return nil
	}
	st, err := r.ensureSurfaceMapState()
	if err != nil {
		return err
	}

	m := &pr.part.Material
	srcMesh := &pr.part.Mesh
	if rd.LODIndex > 0 && int(rd.LODIndex) < len(pr.part.LODs) {
		srcMesh = &pr.part.LODs[rd.LODIndex].Mesh
	}
	sp := st.parts[pr.part]
	if sp == nil {
		sp = &surfaceMapPartGPU{}
		st.parts[pr.part] = sp
	}

	// Ensure UV2 buffer for this mesh (or LOD mesh) if any slot uses UVSet 1 and UV2s is present. It is cached per GPU mesh, which parts share only under one mesh key, so their UV2 are the same: the one kind of part whose UV2 is its own under a shared key, one a lightmap sidecar gave UV2 without expanding it per corner, carries a lightmap and draws through the lightmap path with a lightmap mesh of its own, never reaching here (pr.draw.lm; TestSidecarUV2PartsSharingAMeshNeverReachSurfaceMapUV2).
	resolvedUVs := resolveMaterialSlotUVs(m)
	var uv2Buf *gpu.Buffer
	if resolvedUVs.UsesUV2() && len(srcMesh.UV2s) == len(srcMesh.Positions) && len(srcMesh.UV2s) > 0 {
		uv2Buf = st.uv2Bufs[mesh]
		if uv2Buf == nil || !uv2Buf.Valid() {
			uv2Buf, err = render3d.UploadUV2Buffer(st.baseScope, r.dev, srcMesh.UV2s, render3d.MeshUpload{
				Label:    fmt.Sprintf("%s.mesh.%d.uv2", r.label, rd.MeshID),
				Retained: r.opts.Retained,
			})
			if err != nil {
				return err
			}
			st.uv2Bufs[mesh] = uv2Buf
		}
	}
	sp.uv2Buf = uv2Buf

	// Reuse mesh.tangents or lazily upload srcMesh.Tangents when available.
	tanBuf := mesh.tangents
	if (tanBuf == nil || !tanBuf.Valid()) && len(srcMesh.Tangents) == len(srcMesh.Positions) && len(srcMesh.Tangents) > 0 {
		tanBuf = st.tangentBufs[mesh]
		if tanBuf == nil || !tanBuf.Valid() {
			tanData := encodeTangents(srcMesh.Tangents)
			createTan := func() {
				tanBuf, err = r.dev.CreateBuffer(st.baseScope, gpu.BufferDesc{
					Label:    fmt.Sprintf("%s.mesh.%d.sm.tangents", r.label, rd.MeshID),
					Size:     uint64(len(tanData)),
					Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
					Data:     tanData,
					Retained: r.opts.Retained,
				})
			}
			if st.baseScope != nil {
				st.baseScope.Run(createTan)
			} else {
				createTan()
			}
			if err != nil {
				return err
			}
			st.tangentBufs[mesh] = tanBuf
		}
	}
	sp.tangentBuf = tanBuf

	isColored := rd.PipelineID&coloredPipelineBit != 0 && mesh.colored != nil
	flags := sceneSurfaceFlagsFor(m, uv2Buf != nil, isColored, tanBuf != nil)
	sp.flags = flags

	// Acquire optional textures synchronously (deduplicated through Renderer.textures).
	// Skip acquiring sp.normalTex when sm.normal already holds the normal map texture.
	obj := pr.drawable.Object
	desiredNorm := m.NormalTexture
	if sm.normal != nil && sm.normal.tex != nil {
		desiredNorm = nil
	}
	normChanged, err := r.syncSurfaceMapTexSlot(obj, &sp.normalTex, desiredNorm, false)
	if err != nil {
		return err
	}
	aChg, err := r.syncSurfaceMapTexSlot(obj, &sp.alphaTex, m.AlphaMap, false)
	if err != nil {
		return err
	}
	bChg, err := r.syncSurfaceMapTexSlot(obj, &sp.bumpTex, m.BumpMap, false)
	if err != nil {
		return err
	}
	dChg, err := r.syncSurfaceMapTexSlot(obj, &sp.dispTex, m.DisplacementMap, false)
	if err != nil {
		return err
	}
	daChg, err := r.syncSurfaceMapTexSlot(obj, &sp.detailAlbTex, m.DetailAlbedoTexture, true)
	if err != nil {
		return err
	}
	dnChg, err := r.syncSurfaceMapTexSlot(obj, &sp.detailNrmTex, m.DetailNormalTexture, false)
	if err != nil {
		return err
	}
	dmChg, err := r.syncSurfaceMapTexSlot(obj, &sp.detailMskTex, m.DetailMaskTexture, false)
	if err != nil {
		return err
	}
	flChg, err := r.syncSurfaceMapTexSlot(obj, &sp.flowTex, m.AnisotropyFlowMap, false)
	if err != nil {
		return err
	}
	extraChanged := aChg || bChg || dChg || daChg || dnChg || dmChg || flChg

	// Ensure ring capacity before creating matBG (which binds st.ringBuf).
	if st.ringNext >= st.ringCap {
		if !st.frameStarted && st.ringCap >= sceneSurfaceMaxUnframedRingCap {
			st.ringNext = 0
			for len(st.retired) > sceneSurfaceMaxUnframedRetired {
				item := &st.retired[0]
				for _, bg := range item.bgs {
					if bg != nil {
						_ = bg.Close()
					}
				}
				if item.buf != nil {
					_ = item.buf.Close()
				}
				if item.scope != nil {
					item.scope.Dispose()
				}
				*item = surfaceMapRetiredItem{}
				st.retired = st.retired[1:]
			}
		} else {
			newCap := st.ringCap * 2
			if newCap < sceneSurfaceDefaultRingCap {
				newCap = sceneSurfaceDefaultRingCap
			}
			if err := r.allocSurfaceMapRing(newCap); err != nil {
				return err
			}
		}
	}

	// Scene bind group (@group(1)) with per-material EnvMap override or scene sky cubemap.
	activeCube := skyCube
	envOverride := false
	if m.EnvMap != nil && m.EnvMap.Valid() {
		activeCube = m.EnvMap
		envOverride = true
	}
	sceneBG, err := r.surfaceMapSceneBGFor(activeCube)
	if err != nil {
		return err
	}
	sp.sceneBG = sceneBG

	// Core material bind group (@group(2)).
	if sp.matBG == nil || !sp.matBG.Valid() || sp.ringGen != st.ringGen || sp.matSlot != rd.MaterialID || sp.matGroup != sm.group || normChanged {
		if sp.matBG != nil {
			st.retired = append(st.retired, surfaceMapRetiredItem{bgs: []*gpu.BindGroup{sp.matBG}})
			sp.matBG = nil
		}
		pickShared := func(t *sharedTexture, s *sharedSampler, fb *render3d.GPUTexture) (*gpu.Texture, *gpu.Sampler) {
			gt := fb
			gs := r.defaultSampler
			if t != nil && t.gpu != nil {
				gt = t.gpu
			}
			if s != nil && s.gpu != nil {
				gs = s.gpu
			}
			return gt.Texture(), gs.Sampler()
		}
		bcT, bcS := pickShared(sm.tex, sm.sampler, r.white)
		mrT, mrS := pickShared(sm.maps[0].tex, sm.maps[0].sampler, r.white)
		nT, nS := pickShared(sp.normalTex.tex, sp.normalTex.sampler, st.flatNormal)
		if sm.normal != nil && sm.normal.tex != nil {
			nT, nS = pickShared(sm.normal.tex, sm.normal.sampler, st.flatNormal)
		}
		oT, oS := pickShared(sm.maps[1].tex, sm.maps[1].sampler, r.white)
		eT, eS := pickShared(sm.maps[2].tex, sm.maps[2].sampler, st.blackSRGB)
		var bg *gpu.BindGroup
		createMat := func() {
			bg, err = r.dev.CreateBindGroupDesc(st.bgScope, gpu.BindGroupDesc{
				Label:  r.label + ".sm.mat.bg",
				Layout: st.matLayout,
				Entries: []gpu.BindGroupEntry{
					{Binding: 0, Buffer: st.ringBuf, Size: sceneSurfaceUniformSize},
					{Binding: 1, Texture: bcT},
					{Binding: 2, Sampler: bcS},
					{Binding: 3, Texture: mrT},
					{Binding: 4, Sampler: mrS},
					{Binding: 5, Texture: nT},
					{Binding: 6, Sampler: nS},
					{Binding: 7, Texture: oT},
					{Binding: 8, Sampler: oS},
					{Binding: 9, Texture: eT},
					{Binding: 10, Sampler: eS},
				},
			})
		}
		if st.bgScope != nil {
			st.bgScope.Run(createMat)
		} else {
			createMat()
		}
		if err != nil {
			return err
		}
		sp.matBG = bg
		sp.ringGen = st.ringGen
		sp.matSlot = rd.MaterialID
		sp.matGroup = sm.group
	}

	// Extra maps bind group (@group(3)), only when active.
	ek := sceneSurfaceExtraKey(flags)
	if ek == 0 {
		if sp.extraBG != nil {
			st.retired = append(st.retired, surfaceMapRetiredItem{bgs: []*gpu.BindGroup{sp.extraBG}})
			sp.extraBG = nil
			sp.extraKey = 0
		}
	} else if sp.extraBG == nil || !sp.extraBG.Valid() || sp.extraKey != ek || extraChanged {
		if sp.extraBG != nil {
			st.retired = append(st.retired, surfaceMapRetiredItem{bgs: []*gpu.BindGroup{sp.extraBG}})
			sp.extraBG = nil
		}
		el, err := r.surfaceMapExtraLayoutFor(ek)
		if err != nil {
			return err
		}
		pickSlot := func(s surfaceMapTexSlot, fb *render3d.GPUTexture) (*gpu.Texture, *gpu.Sampler) {
			gt := fb
			gs := r.defaultSampler
			if s.tex != nil && s.tex.gpu != nil {
				gt = s.tex.gpu
			}
			if s.sampler != nil && s.sampler.gpu != nil {
				gs = s.sampler.gpu
			}
			return gt.Texture(), gs.Sampler()
		}
		var entries []gpu.BindGroupEntry
		bind := uint32(0)
		addPair := func(t *gpu.Texture, s *gpu.Sampler) {
			entries = append(entries,
				gpu.BindGroupEntry{Binding: bind, Texture: t},
				gpu.BindGroupEntry{Binding: bind + 1, Sampler: s},
			)
			bind += 2
		}
		if ek&render3d.SurfaceMapFlagAlphaMap != 0 {
			addPair(pickSlot(sp.alphaTex, r.white))
		}
		if ek&render3d.SurfaceMapFlagBumpMap != 0 {
			addPair(pickSlot(sp.bumpTex, r.white))
		}
		if ek&render3d.SurfaceMapFlagDisplacement != 0 {
			addPair(pickSlot(sp.dispTex, r.white))
		}
		if ek&render3d.SurfaceMapFlagDetail != 0 {
			addPair(pickSlot(sp.detailAlbTex, r.white))
			addPair(pickSlot(sp.detailNrmTex, st.flatNormal))
			addPair(pickSlot(sp.detailMskTex, r.white))
		}
		if ek&render3d.SurfaceMapFlagFlowMap != 0 {
			addPair(pickSlot(sp.flowTex, r.white))
		}
		var bg *gpu.BindGroup
		createExtra := func() {
			bg, err = r.dev.CreateBindGroupDesc(st.bgScope, gpu.BindGroupDesc{
				Label:   fmt.Sprintf("%s.sm.extra.bg.%x", r.label, uint32(ek)),
				Layout:  el,
				Entries: entries,
			})
		}
		if st.bgScope != nil {
			st.bgScope.Run(createExtra)
		} else {
			createExtra()
		}
		if err != nil {
			return err
		}
		sp.extraBG = bg
		sp.extraKey = ek
	}

	slot := st.ringNext
	st.ringNext++
	sp.slotOffset = uint64(slot) * st.stride

	if writeGPU {
		enc := r.encodeSceneSurfaceUniform(st.scratch[:], m, world, u, pu, activeCube, envOverride, resolvedUVs)
		r.dev.WriteBuffer(st.ringBuf, sp.slotOffset, enc)
	}
	return nil
}

func (r *Renderer) encodeSceneSurfaceUniform(
	dst []byte,
	m *Material,
	world math3d.Mat4,
	u *render3d.PBRDrawUniform,
	pu *render3d.ProbeIBLUniform,
	activeCube *render3d.GPUCubemap,
	envOverride bool,
	resolvedUVs render3d.MaterialSlotUVs,
) []byte {
	dst = dst[:sceneSurfaceUniformSize]
	putF := func(off int, v float32) {
		if !isFinite32(v) {
			v = 0
		}
		binary.LittleEndian.PutUint32(dst[off:], math.Float32bits(v))
	}
	putMat4 := func(off int, mat math3d.Mat4) {
		for i := range 16 {
			putF(off+i*4, mat[i])
		}
	}
	boolF := func(b bool) float32 {
		if b {
			return 1
		}
		return 0
	}

	normMat := math3d.Mat4Identity()
	if inv, ok := world.Inverse(); ok {
		normMat = inv.Transpose()
	}
	putMat4(0, world)
	putMat4(64, normMat)

	// base_color (128)
	putF(128, u.BaseColor.X)
	putF(132, u.BaseColor.Y)
	putF(136, u.BaseColor.Z)
	putF(140, u.BaseColor.W)
	// emissive_normal (144)
	putF(144, m.Emissive.X)
	putF(148, m.Emissive.Y)
	putF(152, m.Emissive.Z)
	putF(156, effectiveNormalScale(m.NormalScale))
	// pbr_params (160)
	occStrength := float32(0)
	if m.OcclusionTexture != nil && isFinite32(m.OcclusionStrength) {
		occStrength = min(max(m.OcclusionStrength, 0), 1)
	}
	metallic := float32(0)
	if isFinite32(u.PBRParams.X) {
		metallic = min(max(u.PBRParams.X, 0), 1)
	}
	roughness := float32(1)
	if isFinite32(u.PBRParams.Y) {
		roughness = min(max(u.PBRParams.Y, 0), 1)
	}
	putF(160, metallic)
	putF(164, roughness)
	putF(168, occStrength)
	putF(172, sanitizeAlphaCutoff(m.AlphaCutoff))
	// flags (176)
	putF(176, float32(m.AlphaMode))
	putF(180, boolF(m.DoubleSided))
	putF(184, boolF(m.NormalTexture != nil && effectiveNormalScale(m.NormalScale) != 0))
	putF(188, boolF(m.EmissiveTexture != nil))
	// surface_params (192)
	detailNormScale := m.DetailNormalScale
	if !isFinite32(detailNormScale) || detailNormScale == 0 {
		detailNormScale = 1
	}
	putF(192, effectiveNormalScale(m.BumpScale))
	putF(196, m.DisplacementScale)
	putF(200, m.DisplacementBias)
	putF(204, detailNormScale)
	// aniso_detail (208)
	envIntensity := m.EnvMapIntensity
	if envOverride && (!isFinite32(envIntensity) || envIntensity <= 0) {
		envIntensity = 1
	}
	anisoStr := m.Anisotropy.Strength
	if !isFinite32(anisoStr) {
		anisoStr = 0
	}
	anisoStr = min(max(anisoStr, -1), 1)
	anisoRot := m.Anisotropy.Rotation
	if !isFinite32(anisoRot) {
		anisoRot = 0
	}
	putF(208, anisoStr)
	putF(212, anisoRot)
	putF(216, float32(m.DetailBlend))
	putF(220, envIntensity)
	// env_rot_quat (224)
	eq := render3d.SanitizeEnvMapRotation(m.EnvMapRotation)
	putF(224, eq.X)
	putF(228, eq.Y)
	putF(232, eq.Z)
	putF(236, eq.W)
	// env_params (240)
	var maxLOD float32
	if activeCube != nil && activeCube.Valid() {
		maxLOD = activeCube.MaxLOD()
	}
	colorFmt := r.colorFormatFor(r.shading)
	var outputMode float32
	switch {
	case r.opts.LinearOutput:
		outputMode = 2
	case colorFmt.IsSRGB():
		outputMode = 1
	default:
		outputMode = 0
	}
	putF(240, maxLOD)
	putF(244, outputMode)
	putF(248, boolF(m.Unlit))
	putF(252, boolF(envOverride))
	// feature_flags (256)
	putF(256, boolF(m.DetailAlbedoTexture != nil))
	putF(260, boolF(m.DetailNormalTexture != nil))
	putF(264, boolF(m.DetailMaskTexture != nil))
	putF(268, boolF(m.AnisotropyFlowMap != nil))
	// ibl_params (272)
	var iblInt, skyW float32
	if pu != nil {
		iblInt = pu.Intensity
		skyW = pu.SkyWeight
	}
	putF(272, iblInt)
	putF(276, skyW)
	putF(280, 0)
	putF(284, boolF(m.BumpMap != nil && effectiveNormalScale(m.BumpScale) != 0))
	// sh[9] (288..431)
	for k := range 9 {
		var c [3]float32
		if pu != nil {
			c = pu.SH.Coeff[k]
		}
		off := 288 + k*16
		putF(off, c[0])
		putF(off+4, c[1])
		putF(off+8, c[2])
		putF(off+12, 0)
	}
	// uv_rows[20] (432..751)
	slots := [render3d.SurfaceMapSlotCount]render3d.TextureUV{
		resolvedUVs.BaseColor,
		resolvedUVs.MetallicRoughness,
		resolvedUVs.Normal,
		resolvedUVs.Occlusion,
		resolvedUVs.Emissive,
		resolvedUVs.Alpha,
		resolvedUVs.Bump,
		resolvedUVs.Displacement,
		resolvedUVs.Detail,
		resolvedUVs.FlowMap,
	}
	for i, s := range slots {
		s.EncodeRows(dst[432+i*32 : 432+(i+1)*32])
	}
	// layer_meta (752..767): the effective render layer, then the f32 bits of the clamped Material.DepthLayer the vertex stage passes to apply_depth_layer.
	binary.LittleEndian.PutUint32(dst[752:], render3d.EffectiveLayer(u.Layer))
	binary.LittleEndian.PutUint32(dst[756:], math.Float32bits(render3d.ClampDepthLayer(m.DepthLayer)))
	binary.LittleEndian.PutUint32(dst[760:], 0)
	binary.LittleEndian.PutUint32(dst[764:], 0)
	return dst
}

func (r *Renderer) drawSurfaceMapPart(pass *gpu.RenderPass, st *drawState, pr *partRecord, mesh *sharedMesh, rd render3d.ResolvedDraw) bool {
	if r == nil || r.dev == nil || r.dev.IsLost() || r.surfaceMaps == nil || pr == nil || pr.part == nil || pr.trans || pr.draw.lm != nil || drawsToon(&pr.part.Material) || (pr.skin != nil && pr.skin.gpuActive() && !pr.isUnskinnedLOD(rd.LODIndex)) || !pr.drawsSurfaceMaps() {
		return false
	}
	if rd.InvertDither {
		// Secondary LOD cross-fade draw skipped so the part is not drawn twice.
		return true
	}
	sp := r.surfaceMaps.parts[pr.part]
	if sp == nil || sp.sceneBG == nil || !sp.sceneBG.Valid() || sp.matBG == nil || !sp.matBG.Valid() {
		return false
	}
	m := &pr.part.Material
	isColored := sp.flags&render3d.SurfaceMapFlagVertexColors != 0
	if isColored && mesh.colored == nil {
		return false
	}
	if !isColored && mesh.gpu == nil {
		return false
	}
	depthWrite := m.AlphaMode != render3d.AlphaBlend
	switch m.DepthWrite {
	case DepthWriteOn:
		depthWrite = true
	case DepthWriteOff:
		depthWrite = false
	}
	pipe, err := r.surfaceMapPipelineFor(surfaceMapPipeVariantKey{
		flags:       sp.flags,
		colorFmt:    r.colorFormatFor(r.shading),
		sampleCount: r.sampleCountFor(r.shading),
		alphaMode:   m.AlphaMode,
		blend:       m.Blend,
		doubleSided: m.DoubleSided,
		cullFront:   m.CullFront,
		depthWrite:  depthWrite,
		noDepthTest: m.NoDepthTest,
		mirrored:    rd.PipelineID&mirroredPipeline != 0,
	})
	if err != nil || pipe == nil {
		return false
	}
	st.setPipeline(pass, pipe)
	// Surface maps bind their own @group(1), so invalidate st.lightGroup so the next standard PBR draw rebinds r.sceneGroup.
	pass.SetBindGroup(render3d.LightGroup, sp.sceneBG)
	st.lightGroup = nil
	pass.SetBindGroup(render3d.PBRDrawGroup, sp.matBG, uint32(sp.slotOffset))
	if sp.extraBG != nil {
		pass.SetBindGroup(BaseColorGroup, sp.extraBG)
	}
	vbSlot := uint32(1)
	if sp.flags&render3d.SurfaceMapFlagUV2 != 0 && sp.uv2Buf != nil {
		pass.SetVertexBuffer(vbSlot, sp.uv2Buf, 0)
		vbSlot++
	}
	if sp.flags&render3d.SurfaceMapFlagTangents != 0 && sp.tangentBuf != nil {
		pass.SetVertexBuffer(vbSlot, sp.tangentBuf, 0)
	}
	if isColored {
		mesh.colored.Draw(pass)
	} else {
		mesh.gpu.Draw(pass)
	}
	return true
}
