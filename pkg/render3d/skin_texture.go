package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// Scalable GPU skinning constants, full vertex layout offsets/locations, and bind group slots.
const (
	// BoneTexelsPerJoint is the number of RGBA32Float texels storing one mat4x4<f32> joint matrix (4 columns).
	BoneTexelsPerJoint uint32 = 4

	// BoneTextureUniformSize is the byte size of [BoneTextureUniform] (meta: vec4<u32> = tex_width, base_joint_offset, joint_count, flags).
	BoneTextureUniformSize = 16

	// ScalableSkinEnvGroup is the bind group index for [GPUScalableSkinEnv] (combined Fog + DirectionalShadow + IBL) in [LitPBRScalableSkinnedWGSL] and [LitPBRInstancedSkinnedWGSL], avoiding the Group 3 collision because [GPUBoneTexture] is packed into [PBRDrawGroup] (group 2) alongside [PBRDrawUniform].
	ScalableSkinEnvGroup = 3

	// FullSkinnedVertexStride is the byte size of one interleaved full-parity skinned vertex:
	// position (12) + normal (12) + uv (8) + joints (16) + weights (16) + tangent (16) + linear color (16) + uv2 (8) = 104 bytes.
	// Bytes 0..63 and locations 0..4 match [SkinnedVertexLayout] identically.
	FullSkinnedVertexStride = 104

	// FullSkinnedPositionOffset is the byte offset of float32x3 position inside a full skinned vertex.
	FullSkinnedPositionOffset = SkinnedPositionOffset
	// FullSkinnedNormalOffset is the byte offset of float32x3 normal inside a full skinned vertex.
	FullSkinnedNormalOffset = SkinnedNormalOffset
	// FullSkinnedUVOffset is the byte offset of float32x2 UV0 inside a full skinned vertex.
	FullSkinnedUVOffset = SkinnedUVOffset
	// FullSkinnedJointsOffset is the byte offset of uint32x4 joint indices inside a full skinned vertex.
	FullSkinnedJointsOffset = SkinnedJointsOffset
	// FullSkinnedWeightsOffset is the byte offset of float32x4 normalized joint weights inside a full skinned vertex.
	FullSkinnedWeightsOffset = SkinnedWeightsOffset
	// FullSkinnedTangentOffset is the byte offset of float32x4 tangent (xyz + w handedness) inside a full skinned vertex.
	FullSkinnedTangentOffset = 64
	// FullSkinnedColorOffset is the byte offset of float32x4 linear RGBA vertex color inside a full skinned vertex.
	FullSkinnedColorOffset = 80
	// FullSkinnedUV2Offset is the byte offset of float32x2 UV2 inside a full skinned vertex.
	FullSkinnedUV2Offset = 96

	// FullSkinnedPositionLocation is the shader @location of position.
	FullSkinnedPositionLocation = SkinnedPositionLocation
	// FullSkinnedNormalLocation is the shader @location of normal.
	FullSkinnedNormalLocation = SkinnedNormalLocation
	// FullSkinnedUVLocation is the shader @location of UV0.
	FullSkinnedUVLocation = SkinnedUVLocation
	// FullSkinnedJointsLocation is the shader @location of uint32x4 joint indices.
	FullSkinnedJointsLocation = SkinnedJointsLocation
	// FullSkinnedWeightsLocation is the shader @location of float32x4 normalized weights.
	FullSkinnedWeightsLocation = SkinnedWeightsLocation
	// FullSkinnedTangentLocation is the shader @location of float32x4 tangent.
	FullSkinnedTangentLocation = 5
	// FullSkinnedColorLocation is the shader @location of float32x4 linear vertex color.
	FullSkinnedColorLocation = 6
	// FullSkinnedUV2Location is the shader @location of float32x2 UV2.
	FullSkinnedUV2Location = 7

	defaultBoneRingSlots     uint32 = 8
	unframedMaxBoneRingSlots uint32 = 64
	defaultBoneTexMaxRow     uint32 = 2048
	defaultBoneJointCapacity        = 256
	defaultBoneRingRowsMult         = 4
)

// boneTextureStructWGSL declares the uniform metadata block paired with the 2D FormatRGBA32Float bone texture.
const boneTextureStructWGSL = `struct BoneTextureUniform {
	meta: vec4<u32>,
}
`

// boneTextureHelpersWGSL provides portable WGSL helpers for loading mat4x4<f32> joint matrices from a 2D FormatRGBA32Float texture via textureLoad, blending up to four joint influences without mat4 scalar arithmetic, and transforming normals and tangents accurately under non-uniform scale and mirrored transforms (det < 0).
const boneTextureHelpersWGSL = `
fn bone_texel_coord(linear_idx: u32, tex_w: u32) -> vec2<i32> {
	return vec2<i32>(i32(linear_idx % tex_w), i32(linear_idx / tex_w));
}

fn load_bone_matrix(joint_idx: u32, bone_offset: u32) -> mat4x4<f32> {
	if (skin_bones.meta.z == 0u || joint_idx >= skin_bones.meta.z) {
		return mat4x4<f32>(
			vec4<f32>(1.0, 0.0, 0.0, 0.0),
			vec4<f32>(0.0, 1.0, 0.0, 0.0),
			vec4<f32>(0.0, 0.0, 1.0, 0.0),
			vec4<f32>(0.0, 0.0, 0.0, 1.0),
		);
	}
	let tex_w = max(skin_bones.meta.x, 4u);
	let base = (bone_offset + joint_idx) * 4u;
	let c0 = textureLoad(skin_bone_tex, bone_texel_coord(base, tex_w), 0);
	let c1 = textureLoad(skin_bone_tex, bone_texel_coord(base + 1u, tex_w), 0);
	let c2 = textureLoad(skin_bone_tex, bone_texel_coord(base + 2u, tex_w), 0);
	let c3 = textureLoad(skin_bone_tex, bone_texel_coord(base + 3u, tex_w), 0);
	return mat4x4<f32>(c0, c1, c2, c3);
}

fn bone_skin_blend_matrix(joints: vec4<u32>, weights: vec4<f32>, bone_offset: u32) -> mat4x4<f32> {
	var c0 = vec4<f32>(0.0, 0.0, 0.0, 0.0);
	var c1 = vec4<f32>(0.0, 0.0, 0.0, 0.0);
	var c2 = vec4<f32>(0.0, 0.0, 0.0, 0.0);
	var c3 = vec4<f32>(0.0, 0.0, 0.0, 0.0);
	let wsum = weights.x + weights.y + weights.z + weights.w;
	if (wsum <= 1e-6) {
		return load_bone_matrix(joints.x, bone_offset);
	}
	if (weights.x != 0.0) {
		let m = load_bone_matrix(joints.x, bone_offset);
		c0 = c0 + m[0] * weights.x;
		c1 = c1 + m[1] * weights.x;
		c2 = c2 + m[2] * weights.x;
		c3 = c3 + m[3] * weights.x;
	}
	if (weights.y != 0.0) {
		let m = load_bone_matrix(joints.y, bone_offset);
		c0 = c0 + m[0] * weights.y;
		c1 = c1 + m[1] * weights.y;
		c2 = c2 + m[2] * weights.y;
		c3 = c3 + m[3] * weights.y;
	}
	if (weights.z != 0.0) {
		let m = load_bone_matrix(joints.z, bone_offset);
		c0 = c0 + m[0] * weights.z;
		c1 = c1 + m[1] * weights.z;
		c2 = c2 + m[2] * weights.z;
		c3 = c3 + m[3] * weights.z;
	}
	if (weights.w != 0.0) {
		let m = load_bone_matrix(joints.w, bone_offset);
		c0 = c0 + m[0] * weights.w;
		c1 = c1 + m[1] * weights.w;
		c2 = c2 + m[2] * weights.w;
		c3 = c3 + m[3] * weights.w;
	}
	return mat4x4<f32>(c0, c1, c2, c3);
}

fn bone_skin_transform_normal(m: mat4x4<f32>, n: vec3<f32>) -> vec3<f32> {
	let c0 = m[0].xyz;
	let c1 = m[1].xyz;
	let c2 = m[2].xyz;
	let max_len = max(max(length(c0), length(c1)), length(c2));
	var out_n = (m * vec4<f32>(n, 0.0)).xyz;
	if (max_len > 1e-12) {
		let inv_s = 1.0 / max_len;
		let b0 = c0 * inv_s;
		let b1 = c1 * inv_s;
		let b2 = c2 * inv_s;
		let cof0 = cross(b1, b2);
		let cof1 = cross(b2, b0);
		let cof2 = cross(b0, b1);
		let det = dot(b0, cof0);
		if (abs(det) > 1e-12) {
			out_n = (cof0 * n.x + cof1 * n.y + cof2 * n.z) / det;
		}
	}
	let len_sq = dot(out_n, out_n);
	if (len_sq > 1e-12) {
		return normalize(out_n);
	}
	return out_n;
}

fn bone_skin_transform_tangent(m: mat4x4<f32>, tangent: vec4<f32>, skinned_n: vec3<f32>) -> vec4<f32> {
	var st = (m * vec4<f32>(tangent.xyz, 0.0)).xyz;
	let n_len_sq = dot(skinned_n, skinned_n);
	if (n_len_sq > 1e-12) {
		let n = normalize(skinned_n);
		st = st - n * dot(st, n);
	}
	let t_len_sq = dot(st, st);
	if (t_len_sq > 1e-12) {
		st = normalize(st);
	}
	let c0 = m[0].xyz;
	let c1 = m[1].xyz;
	let c2 = m[2].xyz;
	let max_len = max(max(length(c0), length(c1)), length(c2));
	var handed = tangent.w;
	if (max_len > 1e-12) {
		let inv_s = 1.0 / max_len;
		let det = dot(c0 * inv_s, cross(c1 * inv_s, c2 * inv_s));
		if (det < 0.0) {
			handed = -handed;
		}
	}
	return vec4<f32>(st, handed);
}

fn bone_skin_position_at(pos: vec3<f32>, joints: vec4<u32>, weights: vec4<f32>, bone_offset: u32) -> vec3<f32> {
	let m = bone_skin_blend_matrix(joints, weights, bone_offset);
	return (m * vec4<f32>(pos, 1.0)).xyz;
}

fn bone_skin_normal_at(normal: vec3<f32>, joints: vec4<u32>, weights: vec4<f32>, bone_offset: u32) -> vec3<f32> {
	let m = bone_skin_blend_matrix(joints, weights, bone_offset);
	return bone_skin_transform_normal(m, normal);
}

fn bone_skin_tangent_at(tangent: vec4<f32>, skinned_n: vec3<f32>, joints: vec4<u32>, weights: vec4<f32>, bone_offset: u32) -> vec4<f32> {
	let m = bone_skin_blend_matrix(joints, weights, bone_offset);
	return bone_skin_transform_tangent(m, tangent, skinned_n);
}

fn bone_skin_position(pos: vec3<f32>, joints: vec4<u32>, weights: vec4<f32>) -> vec3<f32> {
	return bone_skin_position_at(pos, joints, weights, skin_bones.meta.y);
}

fn bone_skin_normal(normal: vec3<f32>, joints: vec4<u32>, weights: vec4<f32>) -> vec3<f32> {
	return bone_skin_normal_at(normal, joints, weights, skin_bones.meta.y);
}

fn bone_skin_tangent(tangent: vec4<f32>, skinned_n: vec3<f32>, joints: vec4<u32>, weights: vec4<f32>) -> vec4<f32> {
	return bone_skin_tangent_at(tangent, skinned_n, joints, weights, skin_bones.meta.y);
}
`

// BoneTextureWGSLAt returns the portable WGSL bone-texture declarations and skinning helpers bound at @group(group) with dynamic uniform metadata at @binding(metaBinding) and 2D FormatRGBA32Float bone texture at @binding(texBinding).
func BoneTextureWGSLAt(group, metaBinding, texBinding uint32) string {
	return fmt.Sprintf(`%s
@group(%[2]d) @binding(%[3]d) var<uniform> skin_bones: BoneTextureUniform;
@group(%[2]d) @binding(%[4]d) var skin_bone_tex: texture_2d<f32>;
%[5]s`, boneTextureStructWGSL, group, metaBinding, texBinding, boneTextureHelpersWGSL)
}

// BoneTextureWGSLForGroup returns [BoneTextureWGSLAt](group, 0, 1).
func BoneTextureWGSLForGroup(group uint32) string {
	return BoneTextureWGSLAt(group, 0, 1)
}

// BoneTextureWGSL declares the portable 2D bone texture and helpers at [SkinGroup] (@group(1), bindings 0 and 1).
const BoneTextureWGSL = boneTextureStructWGSL + `
@group(1) @binding(0) var<uniform> skin_bones: BoneTextureUniform;
@group(1) @binding(1) var skin_bone_tex: texture_2d<f32>;
` + boneTextureHelpersWGSL

const fullSkinnedVertexInWGSL = `
struct FullSkinnedVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) joints: vec4<u32>,
	@location(4) weights: vec4<f32>,
	@location(5) tangent: vec4<f32>,
	@location(6) color: vec4<f32>,
	@location(7) uv2: vec2<f32>,
}
`

// ScalableSkinnedMeshWGSL is the ready-to-use unlit WGSL module compiled by [NewScalableSkinnedMeshPipeline]. It binds [CameraBuffer] at [CameraGroup] (0) and [GPUBoneTexture] at [SkinGroup] (1), supporting >128 joints with view-aligned normal shading.
const ScalableSkinnedMeshWGSL = CameraWGSL + "\n" + BoneTextureWGSL + skinnedVertexInWGSL + `
struct ScalableSkinnedVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

@vertex
fn vs_main(in: SkinnedVertexIn) -> ScalableSkinnedVertexOut {
	var out: ScalableSkinnedVertexOut;
	let m = bone_skin_blend_matrix(in.joints, in.weights, skin_bones.meta.y);
	let world_pos = (m * vec4<f32>(in.pos, 1.0)).xyz;
	let world_nrm = bone_skin_transform_normal(m, in.normal);
	out.clip = camera.view_proj * vec4<f32>(world_pos, 1.0);
	out.world = world_pos;
	out.normal = world_nrm;
	out.uv = in.uv;
	return out;
}

@fragment
fn fs_main(in: ScalableSkinnedVertexOut) -> @location(0) vec4<f32> {
	var n = vec3<f32>(0.0, 1.0, 0.0);
	if (dot(in.normal, in.normal) > 1e-12) {
		n = normalize(in.normal);
	}
	let view_vec = camera.eye.xyz - in.world * camera.eye.w;
	var v = vec3<f32>(0.0, 0.0, 1.0);
	if (dot(view_vec, view_vec) > 1e-12) {
		v = normalize(view_vec);
	}
	let ndotl = max(dot(n, v), 0.0);
	let shade = 0.25 + 0.75 * ndotl;
	let base = vec3<f32>(0.55 + 0.25 * n.x, 0.55 + 0.25 * n.y, 0.6 + 0.25 * n.z);
	return vec4<f32>(base * shade, 1.0);
}
`

// scalableSkinEnvWGSL declares the combined Group 3 environment block (Fog + DirectionalShadow + IBL) so lit PBR GPU-skinned meshes support all three simultaneously within WebGPU's 4-bind-group ceiling.
const scalableSkinEnvWGSL = FogWGSL + "\n" + FogCameraWGSL + "\n" +
	shadowStructWGSL + "\n" + iblWGSLStruct + `
@group(3) @binding(0) var<uniform> fog: Fog;
@group(3) @binding(1) var<uniform> shadow: ShadowUniforms;
@group(3) @binding(2) var shadow_map: texture_depth_2d;
@group(3) @binding(3) var shadow_sampler: sampler_comparison;
@group(3) @binding(4) var<uniform> ibl: IBLUniform;
@group(3) @binding(5) var ibl_prefilter: texture_cube<f32>;
@group(3) @binding(6) var ibl_sampler: sampler;
` + shadowSampleFnWGSL + "\n" + iblWGSLFuncs

const litPBRScalableSkinDrawDeclWGSL = `
struct PBRDrawUniform {
	model: mat4x4<f32>,
	normal_matrix: mat4x4<f32>,
	base_color: vec4<f32>,
	pbr_params: vec4<f32>,
	emissive: vec4<f32>,
	visibility: vec4<u32>,
	uv_transform: vec4<f32>,
	ext_params: vec4<f32>,
}

@group(2) @binding(0) var<uniform> pbr_draw: PBRDrawUniform;
` + boneTextureStructWGSL + `
@group(2) @binding(1) var<uniform> skin_bones: BoneTextureUniform;
@group(2) @binding(2) var skin_bone_tex: texture_2d<f32>;
@group(2) @binding(3) var skin_normal_tex: texture_2d<f32>;
@group(2) @binding(4) var skin_normal_samp: sampler;
` + boneTextureHelpersWGSL

const litPBRScalableSkinVertexOutWGSL = `
struct ScalablePBRVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world_pos: vec3<f32>,
	@location(1) world_normal: vec3<f32>,
	@location(2) world_tangent: vec4<f32>,
	@location(3) uv: vec2<f32>,
	@location(4) color: vec4<f32>,
}
`

const litPBRScalableSkinFragmentHeadWGSL = `
@fragment
fn fs_main(in: ScalablePBRVertexOut, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {
` + litPBRFlatDerivativesWGSL + `	let normal_texel = textureSample(skin_normal_tex, skin_normal_samp, in.uv);
	let base_rgba = vec4<f32>(pbr_draw.base_color.rgb * max(in.color.rgb, vec3<f32>(0.0)), pbr_draw.base_color.a * max(in.color.a, 0.0));
	if ((pbr_draw.visibility.y & 65536u) != 0u && base_rgba.a <= alpha_hash_threshold(in.clip.xy)) {
		discard;
	}
	let vis_dissolve = pbr_draw.visibility.y & 65535u;
	if (vis_dissolve > 0u && visibility_dither_discard(vis_dissolve, pbr_draw.visibility.y, in.clip.xy)) {
		discard;
	}
	var geom_n = vec3<f32>(0.0, 1.0, 0.0);
	if (dot(in.world_normal, in.world_normal) > 1e-12) {
		geom_n = normalize(in.world_normal);
	}
	if ((pbr_draw.visibility.y & 2097152u) != 0u) {
		geom_n = r3d_flat_normal(geom_n, flat_dp1, flat_dp2);
	}
	var n = geom_n;
	var t = in.world_tangent.xyz - n * dot(n, in.world_tangent.xyz);
	if (dot(t, t) > 1e-12) {
		t = normalize(t);
		var b = cross(n, t) * select(1.0, -1.0, in.world_tangent.w < 0.0);
		if (pbr_draw.pbr_params.w > 0.5 && !front_facing) {
			n = -n;
			t = -t;
			b = -b;
			geom_n = -geom_n;
		}
		let tn = normal_texel.xyz * 2.0 - vec3<f32>(1.0, 1.0, 1.0);
		let perturbed = t * tn.x + b * tn.y + n * tn.z;
		if (dot(perturbed, perturbed) > 1e-12) {
			n = normalize(perturbed);
		}
	} else if (pbr_draw.pbr_params.w > 0.5 && !front_facing) {
		n = -n;
		geom_n = -geom_n;
	}
	let view_vec = camera.eye.xyz - in.world_pos * camera.eye.w;
	var view_dir = vec3<f32>(0.0, 0.0, 1.0);
	if (dot(view_vec, view_vec) > 1e-12) {
		view_dir = normalize(view_vec);
	}
	var dir_vis: f32 = 1.0;
	if (shadow.to_light.w > 0.0 && (pbr_draw.visibility.y & 262144u) == 0u) {
		dir_vis = sample_directional_shadow(in.world_pos, geom_n);
	}
	var lit = shade_pbr_clearcoat_layered_spots(
		in.world_pos,
		n,
		geom_n,
		view_dir,
		base_rgba.rgb,
		pbr_draw.pbr_params.x,
		pbr_draw.pbr_params.y,
		pbr_draw.ext_params.x,
		pbr_draw.ext_params.y,
		dir_vis,
		1.0,
		vec4<f32>(1.0, 1.0, 1.0, 1.0),
		pbr_draw.visibility.x,
		1.0,
	) + pbr_draw.emissive.rgb;
	if (ibl.intensity > 0.0) {
		lit = lit + evaluate_ibl(n, view_dir, base_rgba.rgb, pbr_draw.pbr_params.x, pbr_draw.pbr_params.y, 1.0);
	}
` + litPBRApplyFogWGSL

const litPBRScalableSkinnedPreludeWGSL = CameraWGSL + LightWGSL + pbrDepthLayerHelperWGSL + renderStateHelpersWGSL + "\n" +
	litPBRScalableSkinDrawDeclWGSL + "\n" + scalableSkinEnvWGSL + fullSkinnedVertexInWGSL + litPBRScalableSkinVertexOutWGSL + `
@vertex
fn vs_main(in: FullSkinnedVertexIn) -> ScalablePBRVertexOut {
	var out: ScalablePBRVertexOut;
	let skin_m = bone_skin_blend_matrix(in.joints, in.weights, skin_bones.meta.y);
	let posed_pos = (skin_m * vec4<f32>(in.pos, 1.0)).xyz;
	let posed_nrm = bone_skin_transform_normal(skin_m, in.normal);
	let posed_tan = bone_skin_transform_tangent(skin_m, in.tangent, posed_nrm);
	let world = pbr_draw.model * vec4<f32>(posed_pos, 1.0);
	out.clip = pbr_apply_depth_layer(camera.view_proj * world, camera.proj, bitcast<f32>(pbr_draw.visibility.w));
	out.world_pos = world.xyz;
	out.world_normal = bone_skin_transform_normal(pbr_draw.model, posed_nrm);
	out.world_tangent = bone_skin_transform_tangent(pbr_draw.model, posed_tan, out.world_normal);
	out.uv = in.uv * pbr_draw.uv_transform.xy + pbr_draw.uv_transform.zw;
	out.color = in.color;
	return out;
}
`

// LitPBRScalableSkinnedWGSL is the full-parity Lit PBR + Directional Shadow + Fog + IBL + skinned normal-map tangent + linear vertex-color WGSL module for [GPUFullSkinnedMesh] and [GPUBoneTexture].
const LitPBRScalableSkinnedWGSL = litPBRScalableSkinnedPreludeWGSL + litPBRScalableSkinFragmentHeadWGSL + `	var out_srgb = linear_to_srgb(fogged);
` + litPBRDitherWGSL + `	return vec4<f32>(out_srgb, base_rgba.a);
}
`

const litPBRScalableSkinnedLinearWGSL = litPBRScalableSkinnedPreludeWGSL + litPBRScalableSkinFragmentHeadWGSL + `	return vec4<f32>(fogged, base_rgba.a);
}
`

// ScalableSkinnedShadowDepthWGSL is the depth-only shadow caster vertex shader for [DirectionalShadowMap] with [GPUBoneTexture] at @group(1). Entry point: "vs_shadow".
const ScalableSkinnedShadowDepthWGSL = `struct ShadowCasterUniform {
	light_mvp: mat4x4<f32>,
}

@group(0) @binding(0) var<uniform> shadow_caster: ShadowCasterUniform;
` + "\n" + BoneTextureWGSL + `
struct ScalableSkinnedShadowIn {
	@location(0) pos: vec3<f32>,
	@location(3) joints: vec4<u32>,
	@location(4) weights: vec4<f32>,
}

@vertex
fn vs_shadow(in: ScalableSkinnedShadowIn) -> @builtin(position) vec4<f32> {
	let skinned = bone_skin_position(in.pos, in.joints, in.weights);
	return shadow_caster.light_mvp * vec4<f32>(skinned, 1.0);
}
`

// LocalScalableSkinnedShadowDepthWGSL is the depth-only shadow caster vertex shader for [SpotShadowAtlas] and [PointShadowMap] with [GPUBoneTexture] at @group(1). Entry point: "vs_shadow".
const LocalScalableSkinnedShadowDepthWGSL = `struct LocalShadowCasterUniform {
	light_vp: mat4x4<f32>,
	model: mat4x4<f32>,
}

@group(0) @binding(0) var<uniform> shadow_caster: LocalShadowCasterUniform;
` + "\n" + BoneTextureWGSL + `
struct ScalableSkinnedShadowIn {
	@location(0) pos: vec3<f32>,
	@location(3) joints: vec4<u32>,
	@location(4) weights: vec4<f32>,
}

@vertex
fn vs_shadow(in: ScalableSkinnedShadowIn) -> @builtin(position) vec4<f32> {
	let skinned = bone_skin_position(in.pos, in.joints, in.weights);
	return shadow_caster.light_vp * (shadow_caster.model * vec4<f32>(skinned, 1.0));
}
`

// CascadedScalableSkinnedShadowDepthWGSL is the depth-only shadow caster vertex shader for [CascadedShadowMap] with @group(0) cascade VP, @group(1) dynamic model, and @group(2) [GPUBoneTexture]. Entry point: "vs_shadow".
var CascadedScalableSkinnedShadowDepthWGSL = `struct CSMCascadeUniform {
	light_view_proj: mat4x4<f32>,
}

struct CSMModelUniform {
	world: mat4x4<f32>,
}

@group(0) @binding(0) var<uniform> csm_cascade: CSMCascadeUniform;
@group(1) @binding(0) var<uniform> csm_model: CSMModelUniform;
` + "\n" + BoneTextureWGSLForGroup(2) + `
struct ScalableSkinnedShadowIn {
	@location(0) pos: vec3<f32>,
	@location(3) joints: vec4<u32>,
	@location(4) weights: vec4<f32>,
}

@vertex
fn vs_shadow(in: ScalableSkinnedShadowIn) -> @builtin(position) vec4<f32> {
	let skinned = bone_skin_position(in.pos, in.joints, in.weights);
	return csm_cascade.light_view_proj * (csm_model.world * vec4<f32>(skinned, 1.0));
}
`

func skinRunInScope(s *core.Scope, fn func()) {
	if s == nil {
		fn()
		return
	}
	s.Run(fn)
}

func skinChildScope(parent *core.Scope) *core.Scope {
	if parent == nil {
		return nil
	}
	var child *core.Scope
	parent.Run(func() {
		child = parent.Child()
	})
	return child
}

func skinTrackInScope(s *core.Scope, res GPUResource) uint64 {
	var id uint64
	skinRunInScope(s, func() {
		id = trackGPUResource(s, res)
	})
	return id
}

func skinRegisterCleanup(cx *core.Scope, fn func()) {
	if cx == nil {
		return
	}
	cx.Run(func() {
		cx.Cleanup(fn)
	})
}

func checkSkinScopeAndDevice(cx *core.Scope, dev *gpu.Device) error {
	if cx != nil && cx.Disposed() {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: owning scope is disposed"}
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	return nil
}

func alignedSkinUniformStride(dev *gpu.Device, minSize uint64) uint64 {
	align := uint64(256)
	if dev != nil {
		if lim := uint64(dev.Limits().MinUniformBufferAlignment); lim > align {
			align = lim
		}
	}
	return ((minSize + align - 1) / align) * align
}

// SkinVertexTangent evaluates CPU linear blend skinning for position, normal (using scale-normalized cofactor/determinant for accurate non-uniform scale and mirrored det < 0 handling), and tangent (re-orthogonalized against the skinned normal with handedness flipped when det < 0), matching [BoneTextureWGSL].
func SkinVertexTangent(pos, normal math3d.Vec3, tangent math3d.Vec4, joints [4]uint16, weights math3d.Vec4, matrices []math3d.Mat4) (skinnedPos, skinnedNormal math3d.Vec3, skinnedTangent math3d.Vec4) {
	w := NormalizeSkinWeights(weights)
	ws := [4]float32{w.X, w.Y, w.Z, w.W}
	ident := math3d.Mat4Identity()
	var m math3d.Mat4
	for k, wk := range ws {
		if wk == 0 {
			continue
		}
		jm := ident
		if idx := int(joints[k]); idx < len(matrices) {
			jm = matrices[idx]
		}
		for e := range 16 {
			m[e] += jm[e] * wk
		}
	}
	p4 := m.MulVec4(pos.Vec4(1))
	skinnedPos = math3d.Vec3{X: p4.X, Y: p4.Y, Z: p4.Z}
	skinnedNormal = transformNormalMat4CPU(m, normal)
	skinnedTangent = transformTangentMat4CPU(m, tangent, skinnedNormal)
	return skinnedPos, skinnedNormal, skinnedTangent
}

func transformNormalMat4CPU(m math3d.Mat4, n math3d.Vec3) math3d.Vec3 {
	c0 := math3d.Vec3{X: m[0], Y: m[1], Z: m[2]}
	c1 := math3d.Vec3{X: m[4], Y: m[5], Z: m[6]}
	c2 := math3d.Vec3{X: m[8], Y: m[9], Z: m[10]}
	maxLen := max(max(c0.Len(), c1.Len()), c2.Len())
	outN := m.MulVec4(n.Vec4(0)).XYZ()
	if maxLen > 1e-12 {
		invS := 1 / maxLen
		b0 := c0.Scale(invS)
		b1 := c1.Scale(invS)
		b2 := c2.Scale(invS)
		cof0 := b1.Cross(b2)
		cof1 := b2.Cross(b0)
		cof2 := b0.Cross(b1)
		det := b0.Dot(cof0)
		if math.Abs(float64(det)) > 1e-12 {
			outN = cof0.Scale(n.X).Add(cof1.Scale(n.Y)).Add(cof2.Scale(n.Z)).Scale(1 / det)
		}
	}
	if outN.LenSq() > 1e-12 {
		return outN.Norm()
	}
	return outN
}

func transformTangentMat4CPU(m math3d.Mat4, tangent math3d.Vec4, skinnedN math3d.Vec3) math3d.Vec4 {
	st := m.MulVec4(math3d.Vec4{X: tangent.X, Y: tangent.Y, Z: tangent.Z, W: 0}).XYZ()
	if skinnedN.LenSq() > 1e-12 {
		n := skinnedN.Norm()
		st = st.Sub(n.Scale(st.Dot(n)))
	}
	if st.LenSq() > 1e-12 {
		st = st.Norm()
	}
	c0 := math3d.Vec3{X: m[0], Y: m[1], Z: m[2]}
	c1 := math3d.Vec3{X: m[4], Y: m[5], Z: m[6]}
	c2 := math3d.Vec3{X: m[8], Y: m[9], Z: m[10]}
	maxLen := max(max(c0.Len(), c1.Len()), c2.Len())
	handed := tangent.W
	if maxLen > 1e-12 {
		invS := 1 / maxLen
		det := c0.Scale(invS).Dot(c1.Scale(invS).Cross(c2.Scale(invS)))
		if det < 0 {
			handed = -handed
		}
	}
	return math3d.Vec4{X: st.X, Y: st.Y, Z: st.Z, W: handed}
}

// FullSkinnedVertexLayout returns the full-parity interleaved skinned vertex layout of [GPUFullSkinnedMesh] (stride [FullSkinnedVertexStride] = 104 bytes): position (@0), normal (@1), UV0 (@2), joint indices (@3, uint32x4), normalized weights (@4, float32x4), tangent (@5, float32x4 with .w handedness), linear RGBA vertex color (@6, float32x4), and UV2 (@7, float32x2).
func FullSkinnedVertexLayout() gpu.VertexBufferLayout {
	return gpu.VertexBufferLayout{
		Stride:   FullSkinnedVertexStride,
		StepMode: gpu.StepVertex,
		Attributes: []gpu.VertexAttribute{
			{Format: gpu.VertexFloat32x3, Offset: FullSkinnedPositionOffset, Location: FullSkinnedPositionLocation},
			{Format: gpu.VertexFloat32x3, Offset: FullSkinnedNormalOffset, Location: FullSkinnedNormalLocation},
			{Format: gpu.VertexFloat32x2, Offset: FullSkinnedUVOffset, Location: FullSkinnedUVLocation},
			{Format: gpu.VertexUint32x4, Offset: FullSkinnedJointsOffset, Location: FullSkinnedJointsLocation},
			{Format: gpu.VertexFloat32x4, Offset: FullSkinnedWeightsOffset, Location: FullSkinnedWeightsLocation},
			{Format: gpu.VertexFloat32x4, Offset: FullSkinnedTangentOffset, Location: FullSkinnedTangentLocation},
			{Format: gpu.VertexFloat32x4, Offset: FullSkinnedColorOffset, Location: FullSkinnedColorLocation},
			{Format: gpu.VertexFloat32x2, Offset: FullSkinnedUV2Offset, Location: FullSkinnedUV2Location},
		},
	}
}

// FullVertexDataSize returns the byte length [SkinnedMesh.AppendFullVertexData] appends.
func (m SkinnedMesh) FullVertexDataSize() int {
	return len(m.Positions) * FullSkinnedVertexStride
}

// AppendFullVertexData appends m's vertices in the little-endian interleaved layout of [FullSkinnedVertexLayout] (104 bytes/vertex): positions, normals, UVs, uint32x4 joints, normalized weights, tangents (defaulting to (1,0,0,1)), linear RGBA vertex colors (from LinearColors, or sRGB-decoded Colors, or opaque white), and UV2s (defaulting to zeros).
func (m SkinnedMesh) AppendFullVertexData(dst []byte) []byte {
	n := len(m.Positions)
	if n == 0 {
		return dst
	}
	start := len(dst)
	dst = grow(dst, m.FullVertexDataSize())
	out := dst[start:]
	pos := m.Positions
	hasNormals := len(m.Normals) == n
	hasUVs := len(m.UVs) == n
	hasJoints := len(m.Joints) == n
	hasWeights := len(m.Weights) == n
	hasTangents := len(m.Tangents) == n
	hasLinearColors := len(m.LinearColors) == n
	hasColors := !hasLinearColors && len(m.Colors) == n
	hasUV2s := len(m.UV2s) == n

	if hasColors {
		ensureSRGBLUTs()
	}

	// BCE-free fast path when core attributes (normals, UVs, joints, weights, tangents) are all present.
	if hasNormals && hasUVs && hasJoints && hasWeights && hasTangents && !hasColors {
		nrms := m.Normals[:n]
		uvs := m.UVs[:n]
		joints := m.Joints[:n]
		weights := m.Weights[:n]
		tans := m.Tangents[:n]
		_ = out[n*FullSkinnedVertexStride-1]
		oneBits := math.Float32bits(1)
		for i, p := range pos {
			v := out[:FullSkinnedVertexStride:FullSkinnedVertexStride]
			_ = v[103]
			nr := nrms[i]
			uv := uvs[i]
			j := joints[i]
			w := NormalizeSkinWeights(weights[i])
			tan := tans[i]
			binary.LittleEndian.PutUint32(v[0:4], math.Float32bits(p.X))
			binary.LittleEndian.PutUint32(v[4:8], math.Float32bits(p.Y))
			binary.LittleEndian.PutUint32(v[8:12], math.Float32bits(p.Z))
			binary.LittleEndian.PutUint32(v[12:16], math.Float32bits(nr.X))
			binary.LittleEndian.PutUint32(v[16:20], math.Float32bits(nr.Y))
			binary.LittleEndian.PutUint32(v[20:24], math.Float32bits(nr.Z))
			binary.LittleEndian.PutUint32(v[24:28], math.Float32bits(uv.X))
			binary.LittleEndian.PutUint32(v[28:32], math.Float32bits(uv.Y))
			binary.LittleEndian.PutUint32(v[32:36], uint32(j[0]))
			binary.LittleEndian.PutUint32(v[36:40], uint32(j[1]))
			binary.LittleEndian.PutUint32(v[40:44], uint32(j[2]))
			binary.LittleEndian.PutUint32(v[44:48], uint32(j[3]))
			binary.LittleEndian.PutUint32(v[48:52], math.Float32bits(w.X))
			binary.LittleEndian.PutUint32(v[52:56], math.Float32bits(w.Y))
			binary.LittleEndian.PutUint32(v[56:60], math.Float32bits(w.Z))
			binary.LittleEndian.PutUint32(v[60:64], math.Float32bits(w.W))
			binary.LittleEndian.PutUint32(v[64:68], math.Float32bits(tan.X))
			binary.LittleEndian.PutUint32(v[68:72], math.Float32bits(tan.Y))
			binary.LittleEndian.PutUint32(v[72:76], math.Float32bits(tan.Z))
			binary.LittleEndian.PutUint32(v[76:80], math.Float32bits(tan.W))
			if hasLinearColors {
				col := m.LinearColors[i]
				binary.LittleEndian.PutUint32(v[80:84], math.Float32bits(col.X))
				binary.LittleEndian.PutUint32(v[84:88], math.Float32bits(col.Y))
				binary.LittleEndian.PutUint32(v[88:92], math.Float32bits(col.Z))
				binary.LittleEndian.PutUint32(v[92:96], math.Float32bits(col.W))
			} else {
				binary.LittleEndian.PutUint32(v[80:84], oneBits)
				binary.LittleEndian.PutUint32(v[84:88], oneBits)
				binary.LittleEndian.PutUint32(v[88:92], oneBits)
				binary.LittleEndian.PutUint32(v[92:96], oneBits)
			}
			if hasUV2s {
				uv2 := m.UV2s[i]
				binary.LittleEndian.PutUint32(v[96:100], math.Float32bits(uv2.X))
				binary.LittleEndian.PutUint32(v[100:104], math.Float32bits(uv2.Y))
			} else {
				binary.LittleEndian.PutUint64(v[96:104], 0)
			}
			out = out[FullSkinnedVertexStride:]
		}
		return dst
	}

	_ = out[n*FullSkinnedVertexStride-1]
	for i, p := range pos {
		v := out[:FullSkinnedVertexStride:FullSkinnedVertexStride]
		_ = v[103]
		binary.LittleEndian.PutUint32(v[0:4], math.Float32bits(p.X))
		binary.LittleEndian.PutUint32(v[4:8], math.Float32bits(p.Y))
		binary.LittleEndian.PutUint32(v[8:12], math.Float32bits(p.Z))
		if hasNormals {
			nr := m.Normals[i]
			binary.LittleEndian.PutUint32(v[12:16], math.Float32bits(nr.X))
			binary.LittleEndian.PutUint32(v[16:20], math.Float32bits(nr.Y))
			binary.LittleEndian.PutUint32(v[20:24], math.Float32bits(nr.Z))
		} else {
			clear(v[FullSkinnedNormalOffset:FullSkinnedUVOffset])
		}
		if hasUVs {
			uv := m.UVs[i]
			binary.LittleEndian.PutUint32(v[24:28], math.Float32bits(uv.X))
			binary.LittleEndian.PutUint32(v[28:32], math.Float32bits(uv.Y))
		} else {
			clear(v[FullSkinnedUVOffset:FullSkinnedJointsOffset])
		}
		if hasJoints {
			j := m.Joints[i]
			binary.LittleEndian.PutUint32(v[32:36], uint32(j[0]))
			binary.LittleEndian.PutUint32(v[36:40], uint32(j[1]))
			binary.LittleEndian.PutUint32(v[40:44], uint32(j[2]))
			binary.LittleEndian.PutUint32(v[44:48], uint32(j[3]))
		} else {
			clear(v[FullSkinnedJointsOffset:FullSkinnedWeightsOffset])
		}
		w := math3d.Vec4{X: 1}
		if hasWeights {
			w = NormalizeSkinWeights(m.Weights[i])
		}
		binary.LittleEndian.PutUint32(v[48:52], math.Float32bits(w.X))
		binary.LittleEndian.PutUint32(v[52:56], math.Float32bits(w.Y))
		binary.LittleEndian.PutUint32(v[56:60], math.Float32bits(w.Z))
		binary.LittleEndian.PutUint32(v[60:64], math.Float32bits(w.W))

		tan := math3d.Vec4{X: 1, W: 1}
		if hasTangents {
			tan = m.Tangents[i]
		}
		binary.LittleEndian.PutUint32(v[64:68], math.Float32bits(tan.X))
		binary.LittleEndian.PutUint32(v[68:72], math.Float32bits(tan.Y))
		binary.LittleEndian.PutUint32(v[72:76], math.Float32bits(tan.Z))
		binary.LittleEndian.PutUint32(v[76:80], math.Float32bits(tan.W))

		col := math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}
		if hasLinearColors {
			col = m.LinearColors[i]
		} else if hasColors {
			c := uint32(m.Colors[i])
			col = math3d.Vec4{
				X: srgbByteToLinearF32LUT[byte(c>>24)],
				Y: srgbByteToLinearF32LUT[byte(c>>16)],
				Z: srgbByteToLinearF32LUT[byte(c>>8)],
				W: float32(byte(c)) / 255.0,
			}
		}
		binary.LittleEndian.PutUint32(v[80:84], math.Float32bits(col.X))
		binary.LittleEndian.PutUint32(v[84:88], math.Float32bits(col.Y))
		binary.LittleEndian.PutUint32(v[88:92], math.Float32bits(col.Z))
		binary.LittleEndian.PutUint32(v[92:96], math.Float32bits(col.W))

		if hasUV2s {
			uv2 := m.UV2s[i]
			binary.LittleEndian.PutUint32(v[96:100], math.Float32bits(uv2.X))
			binary.LittleEndian.PutUint32(v[100:104], math.Float32bits(uv2.Y))
		} else {
			binary.LittleEndian.PutUint64(v[96:104], 0)
		}
		out = out[FullSkinnedVertexStride:]
	}
	return dst
}

// SkinnedDrawable is implemented by both [*GPUSkinnedMesh] and [*GPUFullSkinnedMesh], allowing shadow casters and custom passes to bind and draw either vertex layout.
type SkinnedDrawable interface {
	Valid() bool
	Bind(pass *gpu.RenderPass)
	Draw(pass *gpu.RenderPass)
}

// GPUFullSkinnedMesh is an immutable [SkinnedMesh] uploaded once with [FullSkinnedVertexLayout] (positions, normals, UVs, joints, weights, tangents, linear vertex colors, and UV2s) so GPU skinning never re-uploads vertex buffers on pose changes.
type GPUFullSkinnedMesh struct {
	ownerScope  *core.Scope
	baseScope   *core.Scope
	vertices    *gpu.Buffer
	indices     *gpu.Buffer
	vTrackID    uint64
	iTrackID    uint64
	indexFormat gpu.IndexFormat
	vertexCount uint32
	indexCount  uint32
	jointCount  int
	hasTangents bool
	hasColors   bool
	hasUV2      bool
	bounds      math3d.AABB
	closed      bool
}

// UploadFullSkinnedMesh validates m and uploads its immutable [FullSkinnedVertexLayout] vertex buffer and optional index buffer once to dev, owned by cx.
func UploadFullSkinnedMesh(cx *core.Scope, dev *gpu.Device, m SkinnedMesh, opts MeshUpload) (*GPUFullSkinnedMesh, error) {
	if err := m.Validate(); err != nil {
		return nil, err
	}
	if err := checkSkinScopeAndDevice(cx, dev); err != nil {
		return nil, err
	}
	label := opts.Label
	if label == "" {
		label = "full skinned mesh"
	}
	n := len(m.Positions)
	g := &GPUFullSkinnedMesh{
		ownerScope:  cx,
		baseScope:   skinChildScope(cx),
		vertexCount: uint32(n),
		indexCount:  uint32(len(m.Indices)),
		indexFormat: m.IndexFormat(),
		jointCount:  m.JointCount,
		hasTangents: len(m.Tangents) == n,
		hasColors:   len(m.LinearColors) == n || len(m.Colors) == n,
		hasUV2:      len(m.UV2s) == n,
		bounds:      m.Bounds(),
	}
	ok := false
	defer func() {
		if !ok {
			_ = g.Close()
		}
	}()
	var err error
	bp := meshStagingPool.Get().(*[]byte)
	staging := m.AppendFullVertexData((*bp)[:0])
	defer func() {
		if cap(staging) <= maxPooledStagingBytes {
			*bp = staging[:0]
			meshStagingPool.Put(bp)
		}
	}()
	skinRunInScope(g.baseScope, func() {
		g.vertices, err = dev.CreateBuffer(g.baseScope, gpu.BufferDesc{
			Label:    label + " vertices",
			Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
			Data:     staging,
			Retained: opts.Retained,
		})
	})
	if err != nil {
		return nil, err
	}
	g.vTrackID = skinTrackInScope(g.baseScope, GPUResource{
		Label: label + " vertices",
		Kind:  GPUResourceBuffer,
		Bytes: g.vertices.Size(),
		Owner: "skin_scalable",
	})
	if m.Indexed() {
		staging = m.AppendIndexData(staging[:0])
		skinRunInScope(g.baseScope, func() {
			g.indices, err = dev.CreateBuffer(g.baseScope, gpu.BufferDesc{
				Label:    label + " indices",
				Usage:    gpu.UsageIndex | gpu.UsageCopyDst,
				Data:     staging,
				Retained: opts.Retained,
			})
		})
		if err != nil {
			return nil, err
		}
		g.iTrackID = skinTrackInScope(g.baseScope, GPUResource{
			Label: label + " indices",
			Kind:  GPUResourceBuffer,
			Bytes: g.indices.Size(),
			Owner: "skin_scalable",
		})
	}
	skinRegisterCleanup(cx, func() {
		_ = g.Close()
	})
	ok = true
	return g, nil
}

// VertexBuffer returns the immutable [FullSkinnedVertexLayout] vertex buffer.
func (g *GPUFullSkinnedMesh) VertexBuffer() *gpu.Buffer {
	if g == nil {
		return nil
	}
	return g.vertices
}

// IndexBuffer returns the index buffer, or nil for a non-indexed mesh.
func (g *GPUFullSkinnedMesh) IndexBuffer() *gpu.Buffer {
	if g == nil {
		return nil
	}
	return g.indices
}

// IndexFormat returns the index format width.
func (g *GPUFullSkinnedMesh) IndexFormat() gpu.IndexFormat { return g.indexFormat }

// Indexed reports whether the mesh draws through an index buffer.
func (g *GPUFullSkinnedMesh) Indexed() bool { return g != nil && g.indices != nil }

// VertexCount returns the vertex count.
func (g *GPUFullSkinnedMesh) VertexCount() uint32 {
	if g == nil {
		return 0
	}
	return g.vertexCount
}

// IndexCount returns the index count (0 when non-indexed).
func (g *GPUFullSkinnedMesh) IndexCount() uint32 {
	if g == nil {
		return 0
	}
	return g.indexCount
}

// JointCount returns the source skin's joint count (0 if unspecified).
func (g *GPUFullSkinnedMesh) JointCount() int {
	if g == nil {
		return 0
	}
	return g.jointCount
}

// HasTangents reports whether the uploaded mesh carried explicit vertex tangents.
func (g *GPUFullSkinnedMesh) HasTangents() bool { return g != nil && g.hasTangents }

// HasVertexColors reports whether the uploaded mesh carried explicit vertex colors.
func (g *GPUFullSkinnedMesh) HasVertexColors() bool { return g != nil && g.hasColors }

// HasUV2 reports whether the uploaded mesh carried UV2 coordinates.
func (g *GPUFullSkinnedMesh) HasUV2() bool { return g != nil && g.hasUV2 }

// Bounds returns the unskinned bind-pose AABB computed at upload.
func (g *GPUFullSkinnedMesh) Bounds() math3d.AABB {
	if g == nil {
		return math3d.AABBEmpty()
	}
	return g.bounds
}

// ByteSize returns total GPU buffer memory held by g.
func (g *GPUFullSkinnedMesh) ByteSize() uint64 {
	if g == nil || g.closed {
		return 0
	}
	var n uint64
	if g.vertices != nil {
		n += g.vertices.Size()
	}
	if g.indices != nil {
		n += g.indices.Size()
	}
	return n
}

// Valid reports whether g's buffers are open and live.
func (g *GPUFullSkinnedMesh) Valid() bool {
	if g == nil || g.closed || g.vertices == nil || !g.vertices.Valid() {
		return false
	}
	return g.indices == nil || g.indices.Valid()
}

// Bind binds the vertex buffer at slot 0 and optional index buffer on pass.
func (g *GPUFullSkinnedMesh) Bind(pass *gpu.RenderPass) {
	if pass == nil || !g.Valid() {
		return
	}
	pass.SetVertexBuffer(0, g.vertices, 0)
	if g.indices != nil {
		pass.SetIndexBuffer(g.indices, g.indexFormat, 0)
	}
}

// Draw binds g and issues one indexed or non-indexed draw call on pass.
func (g *GPUFullSkinnedMesh) Draw(pass *gpu.RenderPass) {
	if pass == nil || !g.Valid() {
		return
	}
	g.Bind(pass)
	if g.indices != nil {
		pass.DrawIndexed(g.indexCount, 0, 0)
		return
	}
	pass.Draw(g.vertexCount, 0)
}

// Close releases g's GPU buffers and untracks [Resources] entries immediately. Safe to call more than once.
func (g *GPUFullSkinnedMesh) Close() error {
	if g == nil || g.closed {
		return nil
	}
	g.closed = true
	var err error
	untrackGPUResource(g.vTrackID)
	g.vTrackID = 0
	untrackGPUResource(g.iTrackID)
	g.iTrackID = 0
	if g.vertices != nil {
		err = errors.Join(err, g.vertices.Close())
		g.vertices = nil
	}
	if g.indices != nil {
		err = errors.Join(err, g.indices.Close())
		g.indices = nil
	}
	disposeScope(g.baseScope)
	g.baseScope = nil
	return err
}

// BoneTextureBindGroupLayout creates the canonical bind group layout for [GPUBoneTexture] ([BoneTextureWGSL]):
//   - binding 0: dynamic vertex uniform buffer ([BoneTextureUniformSize])
//   - binding 1: vertex texture_2d<f32> (FormatRGBA32Float bone matrix texture)
func BoneTextureBindGroupLayout(cx *core.Scope, dev *gpu.Device) (*gpu.BindGroupLayout, error) {
	if err := checkSkinScopeAndDevice(cx, dev); err != nil {
		return nil, err
	}
	var (
		layout *gpu.BindGroupLayout
		err    error
	)
	skinRunInScope(cx, func() {
		layout, err = dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
			Label: "render3d.bone_texture.layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageVertex, Type: gpu.BindingUniform, HasDynamicOffset: true},
				{Binding: 1, Visibility: gpu.StageVertex, Type: gpu.BindingTexture},
			},
		})
	})
	return layout, err
}

// BoneTextureOptions configures [NewGPUBoneTexture].
type BoneTextureOptions struct {
	// Label names GPU resources in capture tools and [Resources] reports.
	Label string
	// JointCapacity sets the initial bone matrix capacity in joints (default 256).
	JointCapacity int
	// InitialRingSlots sets the initial dynamic-offset uniform ring capacity (default 8).
	InitialRingSlots uint32
	// Retained keeps CPU shadow copies so NSGo restores resources after device loss.
	Retained bool
}

type retiredBoneObj struct {
	scope   *core.Scope
	buf     *gpu.Buffer
	tex     *gpu.Texture
	bg      *gpu.BindGroup
	trackID uint64
}

func (r *retiredBoneObj) close() error {
	untrackGPUResource(r.trackID)
	r.trackID = 0
	var err error
	if r.bg != nil {
		err = errors.Join(err, r.bg.Close())
		r.bg = nil
	}
	if r.buf != nil {
		err = errors.Join(err, r.buf.Close())
		r.buf = nil
	}
	if r.tex != nil {
		err = errors.Join(err, r.tex.Close())
		r.tex = nil
	}
	disposeScope(r.scope)
	r.scope = nil
	return err
}

type stagedBoneUniformRing struct {
	scope   *core.Scope
	buf     *gpu.Buffer
	trackID uint64
	cap     uint32
}

func (s *stagedBoneUniformRing) close() error {
	if s == nil {
		return nil
	}
	untrackGPUResource(s.trackID)
	s.trackID = 0
	var err error
	if s.buf != nil {
		err = s.buf.Close()
		s.buf = nil
	}
	disposeScope(s.scope)
	s.scope = nil
	return err
}

type stagedBoneTex struct {
	scope        *core.Scope
	tex          *gpu.Texture
	trackID      uint64
	texW         uint32
	texH         uint32
	jointsPerRow uint32
}

func (s *stagedBoneTex) close() error {
	if s == nil {
		return nil
	}
	untrackGPUResource(s.trackID)
	s.trackID = 0
	var err error
	if s.tex != nil {
		err = s.tex.Close()
		s.tex = nil
	}
	disposeScope(s.scope)
	s.scope = nil
	return err
}

type stagedBoneBG struct {
	scope *core.Scope
	bg    *gpu.BindGroup
}

func (s *stagedBoneBG) close() error {
	if s == nil {
		return nil
	}
	var err error
	if s.bg != nil {
		err = s.bg.Close()
		s.bg = nil
	}
	disposeScope(s.scope)
	s.scope = nil
	return err
}

// GPUBoneTexture stores joint skinning matrices in a portable 2D [gpu.FormatRGBA32Float] texture (4 texels per mat4x4<f32>) paired with a dynamic-offset metadata uniform ring. It lifts the 128-joint uniform buffer cap up to [MaxBoneTextureJoints] (4096) per skeleton, supports packed multi-instance palettes via [GPUBoneTexture.UpdatePacked], wraps 2D rows automatically within MaxTextureDimension2D, and isolates multiple updates in the same command encoder via ring suballocation and deferred retirement.
type GPUBoneTexture struct {
	ownerScope *core.Scope
	baseScope  *core.Scope
	dev        *gpu.Device
	label      string
	retained   bool
	closed     bool

	layout *gpu.BindGroupLayout

	// Dynamic-offset uniform ring.
	uScope       *core.Scope
	uBuf         *gpu.Buffer
	uTrackID     uint64
	uStride      uint64
	uCap         uint32
	uSlot        uint32
	uWritten     bool
	uSlotDev     *gpu.Device
	uSlotWritten []bool
	uSlotVals    [][BoneTextureUniformSize]byte

	// 2D RGBA32Float bone texture ring (rows suballocated per update within a frame).
	texScope        *core.Scope
	tex             *gpu.Texture
	texTrackID      uint64
	texW            uint32
	texH            uint32
	jointsPerRow    uint32
	rowCursor       uint32
	curRowEnd       uint32
	curBaseJointOff uint32

	// Active bind group binding (uBuf, tex).
	bgScope *core.Scope
	bg      *gpu.BindGroup
	texGen  uint64

	frameStart       bool
	frameReset       bool
	jointCount       int
	packedJointCount int
	uploadCount      uint64
	// frameSeq counts BeginFrame calls, so a user sharing b can tell that the uniform slot and rows of its last update may since have been reused.
	frameSeq uint64

	uScratch   [BoneTextureUniformSize]byte
	matScratch []math3d.Mat4
	retired    []retiredBoneObj
}

// NewGPUBoneTexture creates a portable 2D FormatRGBA32Float bone texture and dynamic uniform ring on dev, owned by cx.
func NewGPUBoneTexture(cx *core.Scope, dev *gpu.Device, opts BoneTextureOptions) (*GPUBoneTexture, error) {
	if err := checkSkinScopeAndDevice(cx, dev); err != nil {
		return nil, err
	}
	if !dev.SupportsFormat(gpu.FormatRGBA32Float) {
		return nil, gpu.Error{Code: gpu.ErrUnsupported, Message: "render3d: device does not support FormatRGBA32Float for GPU bone texture"}
	}
	label := opts.Label
	if label == "" {
		label = "render3d.bone_texture"
	}
	jointCap := opts.JointCapacity
	if jointCap <= 0 {
		jointCap = defaultBoneJointCapacity
	}
	ringSlots := opts.InitialRingSlots
	if ringSlots == 0 {
		ringSlots = defaultBoneRingSlots
	}

	b := &GPUBoneTexture{
		ownerScope: cx,
		baseScope:  skinChildScope(cx),
		dev:        dev,
		label:      label,
		retained:   opts.Retained,
		uStride:    alignedSkinUniformStride(dev, BoneTextureUniformSize),
	}
	ok := false
	defer func() {
		if !ok {
			_ = b.Close()
		}
	}()

	var err error
	b.layout, err = BoneTextureBindGroupLayout(b.baseScope, dev)
	if err != nil {
		return nil, err
	}

	maxDim := dev.Limits().MaxTextureDimension2D
	if maxDim == 0 {
		maxDim = defaultBoneTexMaxRow
	}
	stTex, err := b.stageTexture(dev, uint64(jointCap)*defaultBoneRingRowsMult, maxDim)
	if err != nil {
		return nil, err
	}
	b.commitTexture(stTex)

	encodeBoneTextureUniform(b.uScratch[:], b.texW, 0, 0, 0)
	stU, err := b.stageUniformRing(dev, uint64(ringSlots), b.uScratch[:])
	if err != nil {
		return nil, err
	}
	b.commitUniformRing(stU)
	b.uWritten = true

	stBG, err := b.stageBindGroup(dev, b.uBuf, b.tex)
	if err != nil {
		return nil, err
	}
	b.commitBindGroup(stBG)

	skinRegisterCleanup(cx, func() {
		_ = b.Close()
	})
	ok = true
	return b, nil
}

func encodeBoneTextureUniform(dst []byte, texW, baseJointOff, jointCount, flags uint32) {
	binary.LittleEndian.PutUint32(dst[0:], texW)
	binary.LittleEndian.PutUint32(dst[4:], baseJointOff)
	binary.LittleEndian.PutUint32(dst[8:], jointCount)
	binary.LittleEndian.PutUint32(dst[12:], flags)
}

func chooseBoneTextureDims(minJoints uint64, maxDim uint32) (texW, texH, jointsPerRow uint32, err error) {
	if minJoints == 0 {
		minJoints = 1
	}
	maxJointsPerRow := uint64(maxDim / BoneTexelsPerJoint)
	if maxJointsPerRow == 0 {
		return 0, 0, 0, fmt.Errorf("%w: device MaxTextureDimension2D %d is too small for bone texture", ErrInvalidSkin, maxDim)
	}
	prefMaxW := min(maxDim, defaultBoneTexMaxRow)
	prefJointsPerRow := uint64(prefMaxW / BoneTexelsPerJoint)
	if prefJointsPerRow == 0 {
		prefJointsPerRow = maxJointsPerRow
	}
	jpr := prefJointsPerRow
	if minJoints < jpr {
		jpr = minJoints
	}
	rows := (minJoints + jpr - 1) / jpr
	if rows > uint64(maxDim) {
		jpr = maxJointsPerRow
		rows = (minJoints + jpr - 1) / jpr
	}
	w := jpr * uint64(BoneTexelsPerJoint)
	if w > uint64(maxDim) || rows > uint64(maxDim) || w*rows > math.MaxUint32 {
		return 0, 0, 0, fmt.Errorf("%w: bone texture for %d joints exceeds device MaxTextureDimension2D %d", ErrInvalidSkin, minJoints, maxDim)
	}
	return uint32(w), uint32(rows), uint32(jpr), nil
}

func (b *GPUBoneTexture) stageUniformRing(dev *gpu.Device, slots uint64, initial []byte) (*stagedBoneUniformRing, error) {
	if slots == 0 || slots > math.MaxUint32 || slots > math.MaxUint64/b.uStride {
		return nil, fmt.Errorf("%w: bone uniform ring slot count %d overflows limits", ErrInvalidSkin, slots)
	}
	bufSize := b.uStride * slots
	if bufSize > math.MaxUint32 {
		return nil, fmt.Errorf("%w: bone uniform ring size %d exceeds dynamic offset limit", ErrInvalidSkin, bufSize)
	}
	if lim := dev.Limits().MaxBufferSize; lim > 0 && bufSize > lim {
		return nil, fmt.Errorf("%w: bone uniform ring size %d exceeds MaxBufferSize %d", ErrInvalidSkin, bufSize, lim)
	}
	scope := skinChildScope(b.baseScope)
	var data []byte
	if len(initial) > 0 {
		data = make([]byte, bufSize)
		copy(data, initial)
	}
	var (
		buf *gpu.Buffer
		err error
	)
	skinRunInScope(scope, func() {
		buf, err = dev.CreateBuffer(scope, gpu.BufferDesc{
			Label:    b.label + ".meta",
			Size:     bufSize,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Data:     data,
			Retained: b.retained,
		})
	})
	if err != nil {
		disposeScope(scope)
		return nil, err
	}
	trackID := skinTrackInScope(scope, GPUResource{
		Label: b.label + ".meta",
		Kind:  GPUResourceBuffer,
		Bytes: buf.Size(),
		Owner: "skin_scalable",
	})
	return &stagedBoneUniformRing{scope: scope, buf: buf, trackID: trackID, cap: uint32(slots)}, nil
}

func (b *GPUBoneTexture) commitUniformRing(s *stagedBoneUniformRing) {
	if b.uBuf != nil {
		b.retired = append(b.retired, retiredBoneObj{scope: b.uScope, buf: b.uBuf, trackID: b.uTrackID})
	}
	b.uScope = s.scope
	b.uBuf = s.buf
	b.uTrackID = s.trackID
	b.uCap = s.cap
	b.uSlot = 0
	b.texGen++
	b.uSlotDev = b.dev
	if cap(b.uSlotWritten) < int(s.cap) {
		b.uSlotWritten = make([]bool, s.cap)
		b.uSlotVals = make([][BoneTextureUniformSize]byte, s.cap)
	} else {
		b.uSlotWritten = b.uSlotWritten[:s.cap]
		b.uSlotVals = b.uSlotVals[:s.cap]
		clear(b.uSlotWritten)
	}
	if s.cap > 0 {
		// stageUniformRing initialized slot 0 with initial bytes when created.
		b.uSlotWritten[0] = true
		b.uSlotVals[0] = b.uScratch
	}
}

func (b *GPUBoneTexture) stageTexture(dev *gpu.Device, minJoints uint64, maxDim uint32) (*stagedBoneTex, error) {
	texW, texH, jpr, err := chooseBoneTextureDims(minJoints, maxDim)
	if err != nil {
		return nil, err
	}
	scope := skinChildScope(b.baseScope)
	var tex *gpu.Texture
	skinRunInScope(scope, func() {
		tex, err = dev.CreateTexture(scope, gpu.TextureDesc{
			Label:    b.label + ".bones",
			Width:    texW,
			Height:   texH,
			Format:   gpu.FormatRGBA32Float,
			Usage:    gpu.TextureSampled | gpu.TextureCopyDst,
			Retained: b.retained,
		})
	})
	if err != nil {
		disposeScope(scope)
		return nil, err
	}
	trackID := skinTrackInScope(scope, GPUResource{
		Label:  b.label + ".bones",
		Kind:   GPUResourceTexture,
		Bytes:  uint64(texW) * uint64(texH) * 16,
		Format: gpu.FormatRGBA32Float.String(),
		Owner:  "skin_scalable",
	})
	return &stagedBoneTex{
		scope:        scope,
		tex:          tex,
		trackID:      trackID,
		texW:         texW,
		texH:         texH,
		jointsPerRow: jpr,
	}, nil
}

func (b *GPUBoneTexture) commitTexture(s *stagedBoneTex) {
	if b.tex != nil {
		b.retired = append(b.retired, retiredBoneObj{scope: b.texScope, tex: b.tex, trackID: b.texTrackID})
	}
	b.texScope = s.scope
	b.tex = s.tex
	b.texTrackID = s.trackID
	b.texW = s.texW
	b.texH = s.texH
	b.jointsPerRow = s.jointsPerRow
	b.rowCursor = 0
	b.curRowEnd = 0
	b.texGen++
}

func (b *GPUBoneTexture) stageBindGroup(dev *gpu.Device, uBuf *gpu.Buffer, tex *gpu.Texture) (*stagedBoneBG, error) {
	scope := skinChildScope(b.baseScope)
	var (
		bg  *gpu.BindGroup
		err error
	)
	skinRunInScope(scope, func() {
		bg, err = dev.CreateBindGroupDesc(scope, gpu.BindGroupDesc{
			Label:  b.label + ".bg",
			Layout: b.layout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: uBuf, Size: BoneTextureUniformSize},
				{Binding: 1, Texture: tex},
			},
		})
	})
	if err != nil {
		disposeScope(scope)
		return nil, err
	}
	return &stagedBoneBG{scope: scope, bg: bg}, nil
}

func (b *GPUBoneTexture) commitBindGroup(s *stagedBoneBG) {
	if b.bg != nil {
		b.retired = append(b.retired, retiredBoneObj{scope: b.bgScope, bg: b.bg})
	}
	b.bgScope = s.scope
	b.bg = s.bg
}

func (b *GPUBoneTexture) flushRetired() error {
	var err error
	for i := range b.retired {
		err = errors.Join(err, b.retired[i].close())
	}
	b.retired = b.retired[:0]
	return err
}

// BeginFrame resets the ring cursors for a new frame and releases GPU textures, buffers, and bind groups retired during previous frames' mid-encoder growth. Call once per frame before recording passes.
func (b *GPUBoneTexture) BeginFrame() {
	if b == nil || b.closed {
		return
	}
	_ = b.flushRetired()
	b.frameStart = true
	b.frameReset = true
	b.frameSeq++
}

// MarkBound reserves the active uniform slot and texture row slice for the current command encoder so a subsequent Update in the same frame advances past it instead of overwriting an earlier draw's bone matrices. Called automatically by [GPUBoneTexture.Bind] and composite bind-group wrappers.
func (b *GPUBoneTexture) MarkBound() {
	if b == nil || b.closed {
		return
	}
	if b.frameReset {
		b.frameReset = false
		b.uWritten = true
		if b.rowCursor < b.curRowEnd {
			b.rowCursor = b.curRowEnd
		}
	}
}

// Bind binds b's bind group at group with the current dynamic uniform offset, reserving the active ring slice for the current encoder.
func (b *GPUBoneTexture) Bind(pass *gpu.RenderPass, group uint32) {
	if pass == nil || !b.Valid() {
		return
	}
	b.MarkBound()
	pass.SetBindGroup(group, b.bg, b.DynamicOffset())
}

// Update validates and uploads joints (0..[MaxBoneTextureJoints]) into the next isolated ring slice of b's 2D bone texture and dynamic uniform ring. Never calls dev.Submit.
func (b *GPUBoneTexture) Update(dev *gpu.Device, joints []math3d.Mat4) error {
	if len(joints) > MaxBoneTextureJoints {
		return fmt.Errorf("%w: %d joints exceed MaxBoneTextureJoints (%d)", ErrInvalidSkin, len(joints), MaxBoneTextureJoints)
	}
	return b.updateMatrices(dev, len(joints), joints)
}

// UpdateWithTransform uploads worldTransform * joints[i] for every joint (0..[MaxBoneTextureJoints]) into b without modifying joints.
func (b *GPUBoneTexture) UpdateWithTransform(dev *gpu.Device, worldTransform math3d.Mat4, joints []math3d.Mat4) error {
	if len(joints) > MaxBoneTextureJoints {
		return fmt.Errorf("%w: %d joints exceed MaxBoneTextureJoints (%d)", ErrInvalidSkin, len(joints), MaxBoneTextureJoints)
	}
	if cap(b.matScratch) < len(joints) {
		b.matScratch = make([]math3d.Mat4, len(joints))
	} else {
		b.matScratch = b.matScratch[:len(joints)]
	}
	if isSkinAffineMat4(&worldTransform) {
		for i := range joints {
			if isSkinAffineMat4(&joints[i]) {
				mulSkinAffineMat4Into(&b.matScratch[i], &worldTransform, &joints[i])
			} else {
				b.matScratch[i] = worldTransform.Mul(joints[i])
			}
		}
	} else {
		for i := range joints {
			b.matScratch[i] = worldTransform.Mul(joints[i])
		}
	}
	return b.updateMatrices(dev, len(joints), b.matScratch)
}

// UpdateFromGLTF computes joint matrices for doc.Skins[skinIndex] (supporting >128 joints up to [MaxBoneTextureJoints]) and uploads them into b.
func (b *GPUBoneTexture) UpdateFromGLTF(dev *gpu.Device, doc *gltf.Document, skinIndex int) error {
	return b.UpdateFromGLTFWithTransform(dev, doc, skinIndex, math3d.Mat4Identity())
}

// UpdateFromGLTFWithTransform computes joint matrices for doc.Skins[skinIndex] pre-multiplied by worldTransform and uploads them into b.
func (b *GPUBoneTexture) UpdateFromGLTFWithTransform(dev *gpu.Device, doc *gltf.Document, skinIndex int, worldTransform math3d.Mat4) error {
	if b == nil || b.closed {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: bone texture is nil or closed"}
	}
	mats, err := SkinJointMatricesWithTransform(doc, skinIndex, worldTransform, b.matScratch[:0])
	if err != nil {
		return err
	}
	b.matScratch = mats
	return b.updateMatrices(dev, len(mats), mats)
}

// UpdatePacked uploads packed multi-instance joint matrices into b where each skeleton pose holds jointCount matrices (instance i reads at boneOffset = i * jointCount or an explicit per-instance offset). jointCount must be in [1, MaxBoneTextureJoints] when matrices is non-empty, and len(matrices) must be at least jointCount.
func (b *GPUBoneTexture) UpdatePacked(dev *gpu.Device, jointCount int, matrices []math3d.Mat4) error {
	if len(matrices) == 0 {
		return b.updateMatrices(dev, 0, nil)
	}
	if jointCount <= 0 || jointCount > MaxBoneTextureJoints {
		return fmt.Errorf("%w: packed jointCount %d out of range [1, %d]", ErrInvalidSkin, jointCount, MaxBoneTextureJoints)
	}
	if len(matrices) < jointCount {
		return fmt.Errorf("%w: packed bone slice has %d matrices, fewer than jointCount %d", ErrInvalidSkin, len(matrices), jointCount)
	}
	return b.updateMatrices(dev, jointCount, matrices)
}

func (b *GPUBoneTexture) updatePackedValidated(dev *gpu.Device, jointCount int, matrices []math3d.Mat4) error {
	if len(matrices) == 0 {
		return b.updateMatricesChecked(dev, 0, nil, true)
	}
	if jointCount <= 0 || jointCount > MaxBoneTextureJoints {
		return fmt.Errorf("%w: packed jointCount %d out of range [1, %d]", ErrInvalidSkin, jointCount, MaxBoneTextureJoints)
	}
	if len(matrices) < jointCount {
		return fmt.Errorf("%w: packed bone slice has %d matrices, fewer than jointCount %d", ErrInvalidSkin, len(matrices), jointCount)
	}
	return b.updateMatricesChecked(dev, jointCount, matrices, true)
}

func (b *GPUBoneTexture) updateMatrices(dev *gpu.Device, jointCount int, matrices []math3d.Mat4) error {
	return b.updateMatricesChecked(dev, jointCount, matrices, false)
}

func (b *GPUBoneTexture) updateMatricesChecked(dev *gpu.Device, jointCount int, matrices []math3d.Mat4, preValidated bool) error {
	if b == nil || b.closed {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: bone texture is nil or closed"}
	}
	if b.ownerScope != nil && b.ownerScope.Disposed() {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: bone texture scope is disposed"}
	}
	if dev == nil {
		dev = b.dev
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if !b.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: bone texture resources are not valid"}
	}
	if !preValidated {
		for i := range matrices {
			m := &matrices[i]
			if !mat4AllFinite(m) {
				return fmt.Errorf("%w: bone matrix %d element %d is not finite", ErrInvalidSkin, i, firstNonFiniteMat4(m))
			}
		}
	}
	b.dev = dev

	baseRowStart := uint64(b.rowCursor)
	baseUSlot := uint64(b.uSlot)
	baseUWritten := b.uWritten
	if b.frameReset {
		baseRowStart = 0
		baseUSlot = 0
		baseUWritten = false
	}

	var (
		stagedTex *stagedBoneTex
		stagedU   *stagedBoneUniformRing
		stagedBG  *stagedBoneBG
	)
	committed := false
	defer func() {
		if !committed {
			_ = stagedBG.close()
			_ = stagedU.close()
			_ = stagedTex.close()
		}
	}()

	maxDim := dev.Limits().MaxTextureDimension2D
	if maxDim == 0 {
		maxDim = defaultBoneTexMaxRow
	}

	texW := b.texW
	texH := uint64(b.texH)
	jpr := uint64(b.jointsPerRow)
	rowStart := baseRowStart
	var rowsNeeded uint64
	if len(matrices) > 0 {
		rowsNeeded = (uint64(len(matrices)) + jpr - 1) / jpr
		if rowStart+rowsNeeded > texH {
			unframedMaxRows := min(uint64(maxDim), rowsNeeded*uint64(unframedMaxBoneRingSlots))
			if !b.frameStart && texH >= unframedMaxRows {
				rowStart = 0
			} else {
				maxDeviceJoints := uint64(maxDim/BoneTexelsPerJoint) * uint64(maxDim)
				minJoints := max(texH*jpr*2, (rowStart+rowsNeeded)*jpr)
				if minJoints < uint64(len(matrices)) {
					minJoints = uint64(len(matrices))
				}
				if !b.frameStart && unframedMaxRows*jpr > 0 && minJoints > unframedMaxRows*jpr {
					minJoints = max(unframedMaxRows*jpr, uint64(len(matrices)))
				}
				if maxDeviceJoints > 0 && minJoints > maxDeviceJoints && uint64(len(matrices)) <= maxDeviceJoints {
					minJoints = maxDeviceJoints
				}
				st, err := b.stageTexture(dev, minJoints, maxDim)
				if err != nil {
					return err
				}
				stagedTex = st
				texW = st.texW
				jpr = uint64(st.jointsPerRow)
				rowStart = 0
				rowsNeeded = (uint64(len(matrices)) + jpr - 1) / jpr
			}
		}
	}

	baseJointOff64 := rowStart * jpr
	if baseJointOff64 > math.MaxUint32 {
		return fmt.Errorf("%w: bone texture base joint offset %d overflows uint32", ErrInvalidSkin, baseJointOff64)
	}
	baseJointOff := uint32(baseJointOff64)

	var nextUniform [BoneTextureUniformSize]byte
	encodeBoneTextureUniform(nextUniform[:], texW, baseJointOff, uint32(jointCount), 0)

	uSlot := baseUSlot
	if baseUWritten {
		nextSlot := uSlot + 1
		if nextSlot >= uint64(b.uCap) {
			if !b.frameStart && b.uCap >= unframedMaxBoneRingSlots {
				uSlot = 0
			} else {
				newCap := uint64(b.uCap) * 2
				if !b.frameStart && newCap > uint64(unframedMaxBoneRingSlots) {
					newCap = uint64(unframedMaxBoneRingSlots)
				}
				su, err := b.stageUniformRing(dev, newCap, nextUniform[:])
				if err != nil {
					return err
				}
				stagedU = su
				uSlot = 0
			}
		} else {
			uSlot = nextSlot
		}
	}

	targetUBuf := b.uBuf
	if stagedU != nil {
		targetUBuf = stagedU.buf
	}
	targetTex := b.tex
	if stagedTex != nil {
		targetTex = stagedTex.tex
	}
	if stagedU != nil || stagedTex != nil || b.bg == nil || !b.bg.Valid() {
		sbg, err := b.stageBindGroup(dev, targetUBuf, targetTex)
		if err != nil {
			return err
		}
		stagedBG = sbg
	}

	committed = true
	if stagedTex != nil {
		b.commitTexture(stagedTex)
	}
	if stagedU != nil {
		b.commitUniformRing(stagedU)
	}
	if stagedBG != nil {
		b.commitBindGroup(stagedBG)
	}

	if len(matrices) > 0 {
		// WriteTexture keeps data without copying it, so pack into a fresh buffer that is never
		// written again. When all matrices fit on a single row, upload only the occupied texels
		// instead of padding out to the full texture width.
		var data []byte
		var bytesPerRow uint32
		if rowsNeeded == 1 {
			totalBytes := len(matrices) * 64
			data = make([]byte, totalBytes)
			bytesPerRow = uint32(totalBytes)
		} else {
			rowBytes := int(b.texW) * 16
			data = make([]byte, int(rowsNeeded)*rowBytes)
			bytesPerRow = b.texW * 16
		}
		out := data
		_ = out[len(matrices)*64-1]
		for i := range matrices {
			putMat4(out[:64:64], &matrices[i])
			out = out[64:]
		}
		dev.WriteTexture(b.tex, gpu.TextureCopy{
			Texture: b.tex,
			OriginY: uint32(rowStart),
		}, data, gpu.DataLayout{
			BytesPerRow:  bytesPerRow,
			RowsPerImage: uint32(rowsNeeded),
		})
		b.rowCursor = uint32(rowStart + rowsNeeded)
		b.curRowEnd = b.rowCursor
		b.curBaseJointOff = baseJointOff
	} else {
		b.curBaseJointOff = 0
		if b.frameReset {
			b.rowCursor = 0
			b.curRowEnd = 0
		}
	}

	b.uScratch = nextUniform
	b.uSlot = uint32(uSlot)
	if stagedU == nil {
		slotIdx := int(uSlot)
		if b.uSlotDev != dev || slotIdx >= len(b.uSlotWritten) || !b.uSlotWritten[slotIdx] || b.uSlotVals[slotIdx] != nextUniform {
			dev.WriteBuffer(b.uBuf, uSlot*b.uStride, b.uScratch[:])
			if b.uSlotDev != dev {
				clear(b.uSlotWritten)
				b.uSlotDev = dev
			}
			if slotIdx < len(b.uSlotWritten) {
				b.uSlotWritten[slotIdx] = true
				b.uSlotVals[slotIdx] = nextUniform
			}
		}
	} else if b.uCap > 0 {
		b.uSlotDev = dev
		b.uSlotWritten[0] = true
		b.uSlotVals[0] = nextUniform
	}
	b.uWritten = true
	b.frameReset = false
	b.jointCount = jointCount
	b.packedJointCount = len(matrices)
	b.uploadCount++
	return nil
}

// Layout returns b's bind group layout (identical to [BoneTextureBindGroupLayout]).
func (b *GPUBoneTexture) Layout() *gpu.BindGroupLayout {
	if b == nil {
		return nil
	}
	return b.layout
}

// BindGroup returns b's active bind group. Pair with [GPUBoneTexture.DynamicOffset].
func (b *GPUBoneTexture) BindGroup() *gpu.BindGroup {
	if b == nil {
		return nil
	}
	return b.bg
}

// DynamicOffset returns the byte offset into the uniform ring buffer for the latest upload.
func (b *GPUBoneTexture) DynamicOffset() uint32 {
	if b == nil {
		return 0
	}
	return uint32(uint64(b.uSlot) * b.uStride)
}

// Texture returns the underlying 2D FormatRGBA32Float bone matrix texture.
func (b *GPUBoneTexture) Texture() *gpu.Texture {
	if b == nil {
		return nil
	}
	return b.tex
}

// UniformBuffer returns the underlying dynamic-offset [BoneTextureUniform] ring buffer.
func (b *GPUBoneTexture) UniformBuffer() *gpu.Buffer {
	if b == nil {
		return nil
	}
	return b.uBuf
}

// TextureSize returns the width and height in texels of the bone texture.
func (b *GPUBoneTexture) TextureSize() (width, height uint32) {
	if b == nil {
		return 0, 0
	}
	return b.texW, b.texH
}

// TextureGeneration returns a monotonically increasing generation incremented whenever b's underlying uniform buffer or texture is replaced on growth, allowing composite bind groups to rebuild lazily.
func (b *GPUBoneTexture) TextureGeneration() uint64 {
	if b == nil {
		return 0
	}
	return b.texGen
}

// JointCount returns the per-skeleton joint count from the latest upload.
func (b *GPUBoneTexture) JointCount() int {
	if b == nil {
		return 0
	}
	return b.jointCount
}

// PackedJointCount returns the total number of packed joint matrices uploaded in the latest Update/UpdatePacked call.
func (b *GPUBoneTexture) PackedJointCount() int {
	if b == nil {
		return 0
	}
	return b.packedJointCount
}

// BaseJointOffset returns the starting joint index in the 2D bone texture for the latest upload.
func (b *GPUBoneTexture) BaseJointOffset() uint32 {
	if b == nil {
		return 0
	}
	return b.curBaseJointOff
}

// UploadCount returns how many bone matrix uploads have occurred since creation.
func (b *GPUBoneTexture) UploadCount() uint64 {
	if b == nil {
		return 0
	}
	return b.uploadCount
}

// ByteSize returns total active GPU memory held by b's uniform ring and bone texture.
func (b *GPUBoneTexture) ByteSize() uint64 {
	if b == nil || b.closed {
		return 0
	}
	total := uint64(b.texW) * uint64(b.texH) * 16
	if b.uBuf != nil {
		total += b.uBuf.Size()
	}
	return total
}

// Valid reports whether b's GPU resources are open and live.
func (b *GPUBoneTexture) Valid() bool {
	if b == nil || b.closed {
		return false
	}
	return b.layout != nil && b.layout.Valid() &&
		b.uBuf != nil && b.uBuf.Valid() &&
		b.tex != nil && b.tex.Valid() &&
		b.bg != nil && b.bg.Valid()
}

// Close releases all GPU resources (including retired growth allocations) and untracks all [Resources] entries immediately. Safe to call more than once.
func (b *GPUBoneTexture) Close() error {
	if b == nil || b.closed {
		return nil
	}
	b.closed = true
	var err error
	err = errors.Join(err, b.flushRetired())
	if b.bg != nil {
		err = errors.Join(err, b.bg.Close())
		b.bg = nil
	}
	disposeScope(b.bgScope)
	b.bgScope = nil

	untrackGPUResource(b.uTrackID)
	b.uTrackID = 0
	if b.uBuf != nil {
		err = errors.Join(err, b.uBuf.Close())
		b.uBuf = nil
	}
	disposeScope(b.uScope)
	b.uScope = nil

	untrackGPUResource(b.texTrackID)
	b.texTrackID = 0
	if b.tex != nil {
		err = errors.Join(err, b.tex.Close())
		b.tex = nil
	}
	disposeScope(b.texScope)
	b.texScope = nil

	if b.layout != nil {
		err = errors.Join(err, b.layout.Close())
		b.layout = nil
	}
	disposeScope(b.baseScope)
	b.baseScope = nil
	return err
}

// ScalableSkinDrawBindGroupLayout creates the canonical Group 2 ([PBRDrawGroup]) bind group layout for [GPUScalableSkinDraw]:
//   - binding 0: PBRDrawUniform (vertex + fragment)
//   - binding 1: dynamic BoneTextureUniform (vertex)
//   - binding 2: skin_bone_tex texture_2d<f32> (vertex)
//   - binding 3: skin_normal_tex texture_2d<f32> (fragment)
//   - binding 4: skin_normal_samp sampler (fragment)
func ScalableSkinDrawBindGroupLayout(cx *core.Scope, dev *gpu.Device) (*gpu.BindGroupLayout, error) {
	if err := checkSkinScopeAndDevice(cx, dev); err != nil {
		return nil, err
	}
	var (
		layout *gpu.BindGroupLayout
		err    error
	)
	skinRunInScope(cx, func() {
		layout, err = dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
			Label: "render3d.scalable_skin_draw.layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform},
				{Binding: 1, Visibility: gpu.StageVertex, Type: gpu.BindingUniform, HasDynamicOffset: true},
				{Binding: 2, Visibility: gpu.StageVertex, Type: gpu.BindingTexture},
				{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
		})
	})
	return layout, err
}

// ScalableSkinEnvBindGroupLayout creates the canonical Group 3 ([ScalableSkinEnvGroup]) bind group layout for [GPUScalableSkinEnv], combining Fog, DirectionalShadow, and IBL in one bind group without colliding with skinning.
func ScalableSkinEnvBindGroupLayout(cx *core.Scope, dev *gpu.Device) (*gpu.BindGroupLayout, error) {
	if err := checkSkinScopeAndDevice(cx, dev); err != nil {
		return nil, err
	}
	var (
		layout *gpu.BindGroupLayout
		err    error
	)
	skinRunInScope(cx, func() {
		layout, err = dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
			Label: "render3d.scalable_skin_env.layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingComparisonSampler},
				{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
				{Binding: 5, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 6, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
		})
	})
	return layout, err
}

// ScalableSkinDrawOptions configures [NewGPUScalableSkinDraw].
type ScalableSkinDrawOptions struct {
	Label         string
	NormalTexture *GPUTexture
	NormalSampler *GPUSampler
	Retained      bool
}

// GPUScalableSkinDraw packs a [*PBRDrawBuffer], a [*GPUBoneTexture], and an optional tangent-space normal map into one Group 2 ([PBRDrawGroup]) bind group so [LitPBRScalableSkinnedWGSL] and [LitPBRInstancedSkinnedWGSL] keep Group 3 free for simultaneous Shadow + Fog + IBL.
type GPUScalableSkinDraw struct {
	ownerScope *core.Scope
	baseScope  *core.Scope
	dev        *gpu.Device
	label      string
	retained   bool
	closed     bool

	draw  *PBRDrawBuffer
	bones *GPUBoneTexture

	normalTex     *gpu.Texture
	normalSamp    *gpu.Sampler
	ownFlatTex    *gpu.Texture
	ownFlatTrack  uint64
	ownFlatSamp   *gpu.Sampler
	layout        *gpu.BindGroupLayout
	bgScope       *core.Scope
	bg            *gpu.BindGroup
	syncedBoneGen uint64
	retired       []retiredBoneObj
}

// NewGPUScalableSkinDraw creates a combined Group 2 bind group pairing draw and bones (plus optional tangent-space normal map, defaulting to a 1x1 flat normal (0.5, 0.5, 1.0)). Closing the returned object does not close draw, bones, or caller-provided normal textures/samplers.
func NewGPUScalableSkinDraw(cx *core.Scope, dev *gpu.Device, draw *PBRDrawBuffer, bones *GPUBoneTexture, opts ScalableSkinDrawOptions) (*GPUScalableSkinDraw, error) {
	if err := checkSkinScopeAndDevice(cx, dev); err != nil {
		return nil, err
	}
	if draw == nil || !draw.Valid() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid PBRDrawBuffer"}
	}
	if bones == nil || !bones.Valid() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid GPUBoneTexture"}
	}
	label := opts.Label
	if label == "" {
		label = "render3d.scalable_skin_draw"
	}
	d := &GPUScalableSkinDraw{
		ownerScope: cx,
		baseScope:  skinChildScope(cx),
		dev:        dev,
		label:      label,
		retained:   opts.Retained,
		draw:       draw,
		bones:      bones,
	}
	ok := false
	defer func() {
		if !ok {
			_ = d.Close()
		}
	}()

	var err error
	d.layout, err = ScalableSkinDrawBindGroupLayout(d.baseScope, dev)
	if err != nil {
		return nil, err
	}
	if opts.NormalTexture != nil && opts.NormalTexture.Valid() {
		d.normalTex = opts.NormalTexture.Texture()
	} else {
		skinRunInScope(d.baseScope, func() {
			d.ownFlatTex, err = dev.CreateTexture(d.baseScope, gpu.TextureDesc{
				Label:    label + ".flat_normal",
				Width:    1,
				Height:   1,
				Format:   gpu.FormatRGBA8Unorm,
				Usage:    gpu.TextureSampled | gpu.TextureCopyDst,
				Retained: opts.Retained,
			})
		})
		if err != nil {
			return nil, err
		}
		dev.WriteTexture(d.ownFlatTex, gpu.TextureCopy{Texture: d.ownFlatTex}, []byte{128, 128, 255, 255}, gpu.DataLayout{
			BytesPerRow:  4,
			RowsPerImage: 1,
		})
		d.ownFlatTrack = skinTrackInScope(d.baseScope, GPUResource{
			Label:  label + ".flat_normal",
			Kind:   GPUResourceTexture,
			Bytes:  4,
			Format: gpu.FormatRGBA8Unorm.String(),
			Owner:  "skin_scalable",
		})
		d.normalTex = d.ownFlatTex
	}
	if opts.NormalSampler != nil && opts.NormalSampler.Valid() {
		d.normalSamp = opts.NormalSampler.Sampler()
	} else {
		skinRunInScope(d.baseScope, func() {
			d.ownFlatSamp, err = dev.CreateSampler(d.baseScope, gpu.SamplerDesc{
				Label:     label + ".flat_normal.sampler",
				MinFilter: gpu.FilterLinear,
				MagFilter: gpu.FilterLinear,
				AddressU:  gpu.AddressRepeat,
				AddressV:  gpu.AddressRepeat,
				AddressW:  gpu.AddressRepeat,
				Retained:  opts.Retained,
			})
		})
		if err != nil {
			return nil, err
		}
		d.normalSamp = d.ownFlatSamp
	}

	if err := d.rebuildBindGroup(dev); err != nil {
		return nil, err
	}
	skinRegisterCleanup(cx, func() {
		_ = d.Close()
	})
	ok = true
	return d, nil
}

func (d *GPUScalableSkinDraw) rebuildBindGroup(dev *gpu.Device) error {
	scope := skinChildScope(d.baseScope)
	var (
		bg  *gpu.BindGroup
		err error
	)
	skinRunInScope(scope, func() {
		bg, err = dev.CreateBindGroupDesc(scope, gpu.BindGroupDesc{
			Label:  d.label + ".bg",
			Layout: d.layout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: d.draw.buf, Size: PBRDrawUniformSize},
				{Binding: 1, Buffer: d.bones.UniformBuffer(), Size: BoneTextureUniformSize},
				{Binding: 2, Texture: d.bones.Texture()},
				{Binding: 3, Texture: d.normalTex},
				{Binding: 4, Sampler: d.normalSamp},
			},
		})
	})
	if err != nil {
		disposeScope(scope)
		return err
	}
	if d.bg != nil {
		d.retired = append(d.retired, retiredBoneObj{scope: d.bgScope, bg: d.bg})
	}
	d.bgScope = scope
	d.bg = bg
	d.syncedBoneGen = d.bones.TextureGeneration()
	return nil
}

// BeginFrame flushes retired bind groups from prior frames' bone texture growth.
func (d *GPUScalableSkinDraw) BeginFrame() {
	if d == nil || d.closed {
		return
	}
	for i := range d.retired {
		_ = d.retired[i].close()
	}
	d.retired = d.retired[:0]
}

// Sync rebuilds the bind group if the underlying [GPUBoneTexture] grew its texture or uniform ring, retiring the previous bind group until [GPUScalableSkinDraw.BeginFrame] or [GPUScalableSkinDraw.Close].
func (d *GPUScalableSkinDraw) Sync(dev *gpu.Device) error {
	if d == nil || d.closed {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: scalable skin draw group is nil or closed"}
	}
	if d.ownerScope != nil && d.ownerScope.Disposed() {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: scalable skin draw group scope is disposed"}
	}
	if dev == nil {
		dev = d.dev
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if !d.draw.Valid() || !d.bones.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: underlying draw buffer or bone texture is invalid"}
	}
	if d.bg == nil || !d.bg.Valid() || d.syncedBoneGen != d.bones.TextureGeneration() {
		return d.rebuildBindGroup(dev)
	}
	return nil
}

// Bind syncs if needed, marks the underlying [GPUBoneTexture] bound for same-encoder ring isolation, and binds the combined Group 2 bind group at group with the active bone dynamic offset.
func (d *GPUScalableSkinDraw) Bind(pass *gpu.RenderPass, group uint32) {
	if pass == nil || d == nil || d.closed || !d.draw.Valid() || !d.bones.Valid() {
		return
	}
	if d.syncedBoneGen != d.bones.TextureGeneration() || d.bg == nil || !d.bg.Valid() {
		if err := d.Sync(d.dev); err != nil {
			return
		}
	}
	d.bones.MarkBound()
	pass.SetBindGroup(group, d.bg, d.bones.DynamicOffset())
}

// Layout returns the Group 2 bind group layout.
func (d *GPUScalableSkinDraw) Layout() *gpu.BindGroupLayout {
	if d == nil {
		return nil
	}
	return d.layout
}

// BindGroup returns the active bind group.
func (d *GPUScalableSkinDraw) BindGroup() *gpu.BindGroup {
	if d == nil {
		return nil
	}
	return d.bg
}

// DynamicOffset returns the bone texture's current dynamic uniform offset.
func (d *GPUScalableSkinDraw) DynamicOffset() uint32 {
	if d == nil || d.bones == nil {
		return 0
	}
	return d.bones.DynamicOffset()
}

// Valid reports whether d and its referenced resources are live.
func (d *GPUScalableSkinDraw) Valid() bool {
	return d != nil && !d.closed && d.layout != nil && d.layout.Valid() &&
		d.draw != nil && d.draw.Valid() && d.bones != nil && d.bones.Valid() &&
		d.bg != nil && d.bg.Valid()
}

// Close releases d's owned GPU resources immediately. Safe to call more than once.
func (d *GPUScalableSkinDraw) Close() error {
	if d == nil || d.closed {
		return nil
	}
	d.closed = true
	var err error
	for i := range d.retired {
		err = errors.Join(err, d.retired[i].close())
	}
	d.retired = nil
	if d.bg != nil {
		err = errors.Join(err, d.bg.Close())
		d.bg = nil
	}
	disposeScope(d.bgScope)
	d.bgScope = nil

	untrackGPUResource(d.ownFlatTrack)
	d.ownFlatTrack = 0
	if d.ownFlatTex != nil {
		err = errors.Join(err, d.ownFlatTex.Close())
		d.ownFlatTex = nil
	}
	if d.ownFlatSamp != nil {
		err = errors.Join(err, d.ownFlatSamp.Close())
		d.ownFlatSamp = nil
	}
	if d.layout != nil {
		err = errors.Join(err, d.layout.Close())
		d.layout = nil
	}
	disposeScope(d.baseScope)
	d.baseScope = nil
	return err
}

// ScalableSkinEnvOptions configures [NewGPUScalableSkinEnv]. Any omitted component (nil Fog, nil Shadow, or nil IBL/IBLPrefilter) automatically binds a disabled zero-effect fallback so callers can enable any subset or all three simultaneously.
type ScalableSkinEnvOptions struct {
	Label        string
	Fog          *GPUFogBuffer
	Shadow       *DirectionalShadowMap
	IBL          *GPUIBLBuffer
	IBLPrefilter *GPUCubemap
	Retained     bool
}

// GPUScalableSkinEnv packs optional Fog, DirectionalShadow, and IBL bindings into one Group 3 ([ScalableSkinEnvGroup]) bind group for [LitPBRScalableSkinnedWGSL] and [LitPBRInstancedSkinnedWGSL].
type GPUScalableSkinEnv struct {
	ownerScope *core.Scope
	baseScope  *core.Scope
	dev        *gpu.Device
	label      string
	closed     bool

	layout  *gpu.BindGroupLayout
	bgScope *core.Scope
	bg      *gpu.BindGroup
	retired []retiredBoneObj

	fogBuf       *gpu.Buffer
	shadow       *DirectionalShadowMap
	shadowBuf    *gpu.Buffer
	shadowTex    *gpu.Texture
	shadowSamp   *gpu.Sampler
	shadowFilter ShadowFilter
	iblBuf       *gpu.Buffer
	iblTex       *gpu.Texture
	iblSamp      *gpu.Sampler

	ownFogBuf      *gpu.Buffer
	ownFogTrack    uint64
	ownShadowBuf   *gpu.Buffer
	ownShadowTrack uint64
	ownDepthTex    *gpu.Texture
	ownDepthTrack  uint64
	ownDepthSamp   *gpu.Sampler
	ownIBLBuf      *gpu.Buffer
	ownIBLTrack    uint64
	ownCube        *GPUCubemap
}

// NewGPUScalableSkinEnv creates a combined Group 3 environment bind group on dev, owned by cx. Closing it releases only its own layout, bind group, and internal fallback resources (never caller-owned Fog, Shadow, or IBL objects).
func NewGPUScalableSkinEnv(cx *core.Scope, dev *gpu.Device, opts ScalableSkinEnvOptions) (*GPUScalableSkinEnv, error) {
	if err := checkSkinScopeAndDevice(cx, dev); err != nil {
		return nil, err
	}
	label := opts.Label
	if label == "" {
		label = "render3d.scalable_skin_env"
	}
	e := &GPUScalableSkinEnv{
		ownerScope: cx,
		baseScope:  skinChildScope(cx),
		dev:        dev,
		label:      label,
	}
	ok := false
	defer func() {
		if !ok {
			_ = e.Close()
		}
	}()

	var err error
	e.layout, err = ScalableSkinEnvBindGroupLayout(e.baseScope, dev)
	if err != nil {
		return nil, err
	}

	var fogBuf *gpu.Buffer
	if opts.Fog != nil && opts.Fog.Valid() {
		fogBuf = opts.Fog.buf
	} else {
		var zeroFog [FogUniformSize]byte
		skinRunInScope(e.baseScope, func() {
			e.ownFogBuf, err = dev.CreateBuffer(e.baseScope, gpu.BufferDesc{
				Label:    label + ".fog.zero",
				Size:     FogUniformSize,
				Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
				Data:     zeroFog[:],
				Retained: opts.Retained,
			})
		})
		if err != nil {
			return nil, err
		}
		e.ownFogTrack = skinTrackInScope(e.baseScope, GPUResource{
			Label: label + ".fog.zero",
			Kind:  GPUResourceBuffer,
			Bytes: e.ownFogBuf.Size(),
			Owner: "skin_scalable",
		})
		fogBuf = e.ownFogBuf
	}

	var (
		shadowBuf  *gpu.Buffer
		shadowTex  *gpu.Texture
		shadowSamp *gpu.Sampler
	)
	if opts.Shadow != nil && opts.Shadow.Valid() {
		e.shadow = opts.Shadow
		e.shadowFilter = opts.Shadow.activeFilter
		shadowBuf = opts.Shadow.uniformBuf
		shadowTex = opts.Shadow.DepthTexture()
		if opts.Shadow.activeFilter == ShadowFilterHard {
			shadowSamp = opts.Shadow.nearestSamp
		} else {
			shadowSamp = opts.Shadow.linearSamp
		}
	} else {
		var zeroShadow [ShadowUniformSize]byte
		skinRunInScope(e.baseScope, func() {
			e.ownShadowBuf, err = dev.CreateBuffer(e.baseScope, gpu.BufferDesc{
				Label:    label + ".shadow.zero",
				Size:     ShadowUniformSize,
				Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
				Data:     zeroShadow[:],
				Retained: opts.Retained,
			})
		})
		if err != nil {
			return nil, err
		}
		e.ownShadowTrack = skinTrackInScope(e.baseScope, GPUResource{
			Label: label + ".shadow.zero",
			Kind:  GPUResourceBuffer,
			Bytes: e.ownShadowBuf.Size(),
			Owner: "skin_scalable",
		})
		skinRunInScope(e.baseScope, func() {
			e.ownDepthTex, err = dev.CreateTexture(e.baseScope, gpu.TextureDesc{
				Label:    label + ".shadow.dummy_depth",
				Width:    1,
				Height:   1,
				Format:   gpu.FormatDepth32Float,
				Usage:    gpu.TextureSampled | gpu.TextureRenderAttachment,
				Retained: opts.Retained,
			})
		})
		if err != nil {
			return nil, err
		}
		e.ownDepthTrack = skinTrackInScope(e.baseScope, GPUResource{
			Label:  label + ".shadow.dummy_depth",
			Kind:   GPUResourceTexture,
			Bytes:  4,
			Format: gpu.FormatDepth32Float.String(),
			Owner:  "skin_scalable",
		})
		skinRunInScope(e.baseScope, func() {
			e.ownDepthSamp, err = dev.CreateSampler(e.baseScope, gpu.SamplerDesc{
				Label:     label + ".shadow.dummy_samp",
				MinFilter: gpu.FilterLinear,
				MagFilter: gpu.FilterLinear,
				AddressU:  gpu.AddressClampToEdge,
				AddressV:  gpu.AddressClampToEdge,
				AddressW:  gpu.AddressClampToEdge,
				Compare:   gpu.CompareLessEqual,
				Retained:  opts.Retained,
			})
		})
		if err != nil {
			return nil, err
		}
		shadowBuf = e.ownShadowBuf
		shadowTex = e.ownDepthTex
		shadowSamp = e.ownDepthSamp
	}

	var (
		iblBuf  *gpu.Buffer
		iblTex  *gpu.Texture
		iblSamp *gpu.Sampler
	)
	if opts.IBL != nil && opts.IBL.Valid() && opts.IBLPrefilter != nil && opts.IBLPrefilter.Valid() {
		iblBuf = opts.IBL.buf
		iblTex = opts.IBLPrefilter.Texture()
		iblSamp = opts.IBLPrefilter.Sampler()
	} else {
		var zeroIBL [IBLUniformSize]byte
		skinRunInScope(e.baseScope, func() {
			e.ownIBLBuf, err = dev.CreateBuffer(e.baseScope, gpu.BufferDesc{
				Label:    label + ".ibl.zero",
				Size:     IBLUniformSize,
				Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
				Data:     zeroIBL[:],
				Retained: opts.Retained,
			})
		})
		if err != nil {
			return nil, err
		}
		e.ownIBLTrack = skinTrackInScope(e.baseScope, GPUResource{
			Label: label + ".ibl.zero",
			Kind:  GPUResourceBuffer,
			Bytes: e.ownIBLBuf.Size(),
			Owner: "skin_scalable",
		})
		px := image.NewRGBA(image.Rect(0, 0, 1, 1))
		px.SetRGBA(0, 0, color.RGBA{A: 255})
		cm := &Cubemap{Faces: [6]*image.RGBA{px, px, px, px, px, px}}
		skinRunInScope(e.baseScope, func() {
			e.ownCube, err = UploadCubemap(e.baseScope, dev, cm, CubemapUpload{
				Label:    label + ".ibl.dummy_cube",
				Retained: opts.Retained,
			})
		})
		if err != nil {
			return nil, err
		}
		iblBuf = e.ownIBLBuf
		iblTex = e.ownCube.Texture()
		iblSamp = e.ownCube.Sampler()
	}

	e.fogBuf = fogBuf
	e.shadowBuf = shadowBuf
	e.shadowTex = shadowTex
	e.shadowSamp = shadowSamp
	e.iblBuf = iblBuf
	e.iblTex = iblTex
	e.iblSamp = iblSamp

	if err := e.rebuildBindGroup(dev); err != nil {
		return nil, err
	}
	skinRegisterCleanup(cx, func() {
		_ = e.Close()
	})
	ok = true
	return e, nil
}

func (e *GPUScalableSkinEnv) rebuildBindGroup(dev *gpu.Device) error {
	scope := skinChildScope(e.baseScope)
	var (
		bg  *gpu.BindGroup
		err error
	)
	skinRunInScope(scope, func() {
		bg, err = dev.CreateBindGroupDesc(scope, gpu.BindGroupDesc{
			Label:  e.label + ".bg",
			Layout: e.layout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: e.fogBuf, Size: FogUniformSize},
				{Binding: 1, Buffer: e.shadowBuf, Size: ShadowUniformSize},
				{Binding: 2, Texture: e.shadowTex},
				{Binding: 3, Sampler: e.shadowSamp},
				{Binding: 4, Buffer: e.iblBuf, Size: IBLUniformSize},
				{Binding: 5, Texture: e.iblTex},
				{Binding: 6, Sampler: e.iblSamp},
			},
		})
	})
	if err != nil {
		disposeScope(scope)
		return err
	}
	if e.bg != nil {
		e.retired = append(e.retired, retiredBoneObj{scope: e.bgScope, bg: e.bg})
	}
	e.bgScope = scope
	e.bg = bg
	return nil
}

// BeginFrame flushes retired environment bind groups from prior frames' shadow filter updates.
func (e *GPUScalableSkinEnv) BeginFrame() {
	if e == nil || e.closed {
		return
	}
	for i := range e.retired {
		_ = e.retired[i].close()
	}
	e.retired = e.retired[:0]
}

// Sync refreshes the environment bind group if the bound [DirectionalShadowMap]'s active filter mode changed, retiring the previous bind group until [GPUScalableSkinEnv.BeginFrame] or [GPUScalableSkinEnv.Close].
func (e *GPUScalableSkinEnv) Sync(dev *gpu.Device) error {
	if e == nil || e.closed {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: scalable skin env group is nil or closed"}
	}
	if e.ownerScope != nil && e.ownerScope.Disposed() {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: scalable skin env group scope is disposed"}
	}
	if dev == nil {
		dev = e.dev
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if e.shadow != nil && e.shadow.Valid() && (e.shadow.activeFilter != e.shadowFilter || e.bg == nil || !e.bg.Valid()) {
		e.shadowFilter = e.shadow.activeFilter
		if e.shadow.activeFilter == ShadowFilterHard {
			e.shadowSamp = e.shadow.nearestSamp
		} else {
			e.shadowSamp = e.shadow.linearSamp
		}
		return e.rebuildBindGroup(dev)
	}
	return nil
}

// Bind syncs shadow filter sampler changes if needed and binds e at group on pass.
func (e *GPUScalableSkinEnv) Bind(pass *gpu.RenderPass, group uint32) {
	if pass == nil || e == nil || e.closed {
		return
	}
	if e.shadow != nil && e.shadow.Valid() && e.shadow.activeFilter != e.shadowFilter {
		if err := e.Sync(e.dev); err != nil {
			return
		}
	}
	if !e.Valid() {
		return
	}
	pass.SetBindGroup(group, e.bg)
}

// Layout returns e's Group 3 bind group layout.
func (e *GPUScalableSkinEnv) Layout() *gpu.BindGroupLayout {
	if e == nil {
		return nil
	}
	return e.layout
}

// BindGroup returns e's bind group.
func (e *GPUScalableSkinEnv) BindGroup() *gpu.BindGroup {
	if e == nil {
		return nil
	}
	return e.bg
}

// Valid reports whether e's GPU resources are open and live.
func (e *GPUScalableSkinEnv) Valid() bool {
	return e != nil && !e.closed && e.layout != nil && e.layout.Valid() && e.bg != nil && e.bg.Valid()
}

// Close releases e's owned GPU resources immediately. Safe to call more than once.
func (e *GPUScalableSkinEnv) Close() error {
	if e == nil || e.closed {
		return nil
	}
	e.closed = true
	var err error
	for i := range e.retired {
		err = errors.Join(err, e.retired[i].close())
	}
	e.retired = nil
	if e.bg != nil {
		err = errors.Join(err, e.bg.Close())
		e.bg = nil
	}
	disposeScope(e.bgScope)
	e.bgScope = nil
	if e.layout != nil {
		err = errors.Join(err, e.layout.Close())
		e.layout = nil
	}
	untrackGPUResource(e.ownFogTrack)
	e.ownFogTrack = 0
	if e.ownFogBuf != nil {
		err = errors.Join(err, e.ownFogBuf.Close())
		e.ownFogBuf = nil
	}
	untrackGPUResource(e.ownShadowTrack)
	e.ownShadowTrack = 0
	if e.ownShadowBuf != nil {
		err = errors.Join(err, e.ownShadowBuf.Close())
		e.ownShadowBuf = nil
	}
	untrackGPUResource(e.ownDepthTrack)
	e.ownDepthTrack = 0
	if e.ownDepthTex != nil {
		err = errors.Join(err, e.ownDepthTex.Close())
		e.ownDepthTex = nil
	}
	if e.ownDepthSamp != nil {
		err = errors.Join(err, e.ownDepthSamp.Close())
		e.ownDepthSamp = nil
	}
	untrackGPUResource(e.ownIBLTrack)
	e.ownIBLTrack = 0
	if e.ownIBLBuf != nil {
		err = errors.Join(err, e.ownIBLBuf.Close())
		e.ownIBLBuf = nil
	}
	if e.ownCube != nil {
		err = errors.Join(err, e.ownCube.Close())
		e.ownCube = nil
	}
	disposeScope(e.baseScope)
	e.baseScope = nil
	return err
}

// ScalableSkinPipelineOptions configures scalable GPU skinning color pipelines.
type ScalableSkinPipelineOptions struct {
	Label               string
	ColorFormat         gpu.TextureFormat
	DepthFormat         gpu.TextureFormat
	DoubleSided         bool
	FrontFace           gpu.FrontFace
	SampleCount         int
	LinearOutput        bool
	ReversedZ           bool
	UseFullVertexLayout bool
	Retained            bool
}

// ScalableSkinShadowPipelineOptions configures depth-only scalable GPU skinning shadow pipelines.
type ScalableSkinShadowPipelineOptions struct {
	Label               string
	DepthFormat         gpu.TextureFormat
	CullMode            gpu.CullMode
	FrontFace           gpu.FrontFace
	DepthBias           int32
	DepthBiasSlopeScale float32
	UseFullVertexLayout bool
	Retained            bool
}

func resolveScalableSkinColorFormat(dev *gpu.Device, colorFmt gpu.TextureFormat) gpu.TextureFormat {
	if colorFmt == gpu.FormatUndefined && dev != nil {
		colorFmt = dev.SurfaceFormat()
	}
	if colorFmt == gpu.FormatUndefined {
		colorFmt = gpu.FormatRGBA8Unorm
	}
	return colorFmt
}

func buildScalableSkinColorPipeline(cx *core.Scope, dev *gpu.Device, src, defaultLabel string, layouts []*gpu.BindGroupLayout, vbufs []gpu.VertexBufferLayout, opts ScalableSkinPipelineOptions) (*gpu.Pipeline, error) {
	if err := checkSkinScopeAndDevice(cx, dev); err != nil {
		return nil, err
	}
	for i, l := range layouts {
		if l == nil || !l.Valid() {
			return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: fmt.Sprintf("render3d: invalid bind group layout at index %d", i)}
		}
	}
	colorFmt := resolveScalableSkinColorFormat(dev, opts.ColorFormat)
	mod, err := compileCachedWGSL(src)
	if err != nil {
		return nil, fmt.Errorf("render3d: compile %s shader: %w", defaultLabel, err)
	}
	cull := gpu.CullBack
	if opts.DoubleSided {
		cull = gpu.CullNone
	}
	front := opts.FrontFace
	if front != gpu.FrontCW {
		front = gpu.FrontCCW
	}
	samples := ClampSampleCount(dev, opts.SampleCount)
	label := opts.Label
	if label == "" {
		label = defaultLabel
	}
	desc := gpu.PipelineDesc{
		Label:         label,
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Layouts:       layouts,
		VertexBuffers: vbufs,
		Primitive: gpu.PrimitiveState{
			Topology:  gpu.TopologyTriangleList,
			FrontFace: front,
			CullMode:  cull,
		},
		Targets:      []gpu.ColorTargetState{{Format: colorFmt, WriteMask: gpu.ColorWriteAll}},
		DepthStencil: DepthStencilState(opts.DepthFormat, true, opts.ReversedZ),
		SampleCount:  samples,
		Retained:     opts.Retained,
	}
	var pipe *gpu.Pipeline
	skinRunInScope(cx, func() {
		pipe, err = dev.CreatePipeline(cx, desc)
	})
	return pipe, err
}

func scalableSkinShadowVertexLayout(full bool) gpu.VertexBufferLayout {
	stride := uint64(SkinnedVertexStride)
	if full {
		stride = FullSkinnedVertexStride
	}
	return gpu.VertexBufferLayout{
		Stride:   stride,
		StepMode: gpu.StepVertex,
		Attributes: []gpu.VertexAttribute{
			{Format: gpu.VertexFloat32x3, Offset: SkinnedPositionOffset, Location: SkinnedPositionLocation},
			{Format: gpu.VertexUint32x4, Offset: SkinnedJointsOffset, Location: SkinnedJointsLocation},
			{Format: gpu.VertexFloat32x4, Offset: SkinnedWeightsOffset, Location: SkinnedWeightsLocation},
		},
	}
}

func buildScalableSkinShadowPipeline(cx *core.Scope, dev *gpu.Device, src, defaultLabel string, layouts []*gpu.BindGroupLayout, vbufs []gpu.VertexBufferLayout, opts ScalableSkinShadowPipelineOptions) (*gpu.Pipeline, error) {
	if err := checkSkinScopeAndDevice(cx, dev); err != nil {
		return nil, err
	}
	for i, l := range layouts {
		if l == nil || !l.Valid() {
			return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: fmt.Sprintf("render3d: invalid shadow bind group layout at index %d", i)}
		}
	}
	if !finite(opts.DepthBiasSlopeScale) {
		return nil, fmt.Errorf("%w: DepthBiasSlopeScale %v must be finite", ErrInvalidShadow, opts.DepthBiasSlopeScale)
	}
	if opts.CullMode != gpu.CullNone && opts.CullMode != gpu.CullFront && opts.CullMode != gpu.CullBack {
		return nil, fmt.Errorf("%w: invalid CullMode %d", ErrInvalidShadow, opts.CullMode)
	}
	mod, err := compileCachedWGSL(src)
	if err != nil {
		return nil, fmt.Errorf("render3d: compile %s shader: %w", defaultLabel, err)
	}
	depthFmt := opts.DepthFormat
	if depthFmt == gpu.FormatUndefined {
		depthFmt = gpu.FormatDepth32Float
	}
	front := opts.FrontFace
	if front != gpu.FrontCW {
		front = gpu.FrontCCW
	}
	label := opts.Label
	if label == "" {
		label = defaultLabel
	}
	var pipe *gpu.Pipeline
	skinRunInScope(cx, func() {
		pipe, err = dev.CreatePipeline(cx, gpu.PipelineDesc{
			Label:         label,
			Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_shadow"},
			Layouts:       layouts,
			VertexBuffers: vbufs,
			Primitive: gpu.PrimitiveState{
				Topology:  gpu.TopologyTriangleList,
				FrontFace: front,
				CullMode:  opts.CullMode,
			},
			DepthStencil: &gpu.DepthStencilState{
				Format:              depthFmt,
				DepthWrite:          true,
				DepthCompare:        gpu.CompareLess,
				DepthBias:           opts.DepthBias,
				DepthBiasSlopeScale: opts.DepthBiasSlopeScale,
			},
			Retained: opts.Retained,
		})
	})
	return pipe, err
}

// NewScalableSkinnedMeshPipeline compiles [ScalableSkinnedMeshWGSL] for unlit GPU skinning with [GPUBoneTexture] at [SkinGroup] (1). Set opts.UseFullVertexLayout when drawing [*GPUFullSkinnedMesh], or leave false for [*GPUSkinnedMesh].
func NewScalableSkinnedMeshPipeline(cx *core.Scope, dev *gpu.Device, camLayout, boneLayout *gpu.BindGroupLayout, opts ScalableSkinPipelineOptions) (*gpu.Pipeline, error) {
	vlayout := SkinnedVertexLayout()
	if opts.UseFullVertexLayout {
		vlayout = FullSkinnedVertexLayout()
	}
	return buildScalableSkinColorPipeline(cx, dev, ScalableSkinnedMeshWGSL, "render3d.scalable_skinned_mesh",
		[]*gpu.BindGroupLayout{camLayout, boneLayout},
		[]gpu.VertexBufferLayout{vlayout}, opts)
}

// NewLitPBRScalableSkinnedPipeline compiles [LitPBRScalableSkinnedWGSL] (or its linear variant when opts.LinearOutput is set or the resolved color format is sRGB so hardware sRGB encoding does not double-gamma) using [FullSkinnedVertexLayout] with simultaneous PBR lighting (group 1), [GPUScalableSkinDraw] (group 2: PBRDrawUniform + GPUBoneTexture + normal map), and [GPUScalableSkinEnv] (group 3: Fog + DirectionalShadow + IBL).
func NewLitPBRScalableSkinnedPipeline(cx *core.Scope, dev *gpu.Device, camLayout, lightLayout, skinDrawLayout, skinEnvLayout *gpu.BindGroupLayout, opts ScalableSkinPipelineOptions) (*gpu.Pipeline, error) {
	colorFmt := resolveScalableSkinColorFormat(dev, opts.ColorFormat)
	opts.ColorFormat = colorFmt
	src := LitPBRScalableSkinnedWGSL
	if opts.LinearOutput || colorFmt.IsSRGB() {
		src = litPBRScalableSkinnedLinearWGSL
	}
	return buildScalableSkinColorPipeline(cx, dev, src, "render3d.lit_pbr_scalable_skinned",
		[]*gpu.BindGroupLayout{camLayout, lightLayout, skinDrawLayout, skinEnvLayout},
		[]gpu.VertexBufferLayout{FullSkinnedVertexLayout()}, opts)
}

// NewScalableSkinnedShadowPipeline compiles [ScalableSkinnedShadowDepthWGSL] for [DirectionalShadowMap] shadow caster passes using [GPUBoneTexture] at @group(1).
func NewScalableSkinnedShadowPipeline(cx *core.Scope, dev *gpu.Device, casterLayout, boneLayout *gpu.BindGroupLayout, opts ScalableSkinShadowPipelineOptions) (*gpu.Pipeline, error) {
	return buildScalableSkinShadowPipeline(cx, dev, ScalableSkinnedShadowDepthWGSL, "render3d.scalable_skinned_shadow",
		[]*gpu.BindGroupLayout{casterLayout, boneLayout},
		[]gpu.VertexBufferLayout{scalableSkinShadowVertexLayout(opts.UseFullVertexLayout)}, opts)
}

// NewLocalScalableSkinnedShadowPipeline compiles [LocalScalableSkinnedShadowDepthWGSL] for [SpotShadowAtlas] and [PointShadowMap] shadow caster passes using [GPUBoneTexture] at @group(1).
func NewLocalScalableSkinnedShadowPipeline(cx *core.Scope, dev *gpu.Device, casterLayout, boneLayout *gpu.BindGroupLayout, opts ScalableSkinShadowPipelineOptions) (*gpu.Pipeline, error) {
	return buildScalableSkinShadowPipeline(cx, dev, LocalScalableSkinnedShadowDepthWGSL, "render3d.local_scalable_skinned_shadow",
		[]*gpu.BindGroupLayout{casterLayout, boneLayout},
		[]gpu.VertexBufferLayout{scalableSkinShadowVertexLayout(opts.UseFullVertexLayout)}, opts)
}

// NewCascadedScalableSkinnedShadowPipeline compiles [CascadedScalableSkinnedShadowDepthWGSL] for [CascadedShadowMap] shadow caster passes using [GPUBoneTexture] at @group(2).
func NewCascadedScalableSkinnedShadowPipeline(cx *core.Scope, dev *gpu.Device, cascadeLayout, modelLayout, boneLayout *gpu.BindGroupLayout, opts ScalableSkinShadowPipelineOptions) (*gpu.Pipeline, error) {
	return buildScalableSkinShadowPipeline(cx, dev, CascadedScalableSkinnedShadowDepthWGSL, "render3d.csm_scalable_skinned_shadow",
		[]*gpu.BindGroupLayout{cascadeLayout, modelLayout, boneLayout},
		[]gpu.VertexBufferLayout{scalableSkinShadowVertexLayout(opts.UseFullVertexLayout)}, opts)
}

// DrawScalableSkinnedCaster records one GPU-skinned shadow caster ([*GPUFullSkinnedMesh] or [*GPUSkinnedMesh]) inside an active [DirectionalShadowMap.BeginShadowPass] render pass using pipe (created via [NewScalableSkinnedShadowPipeline]).
func (s *DirectionalShadowMap) DrawScalableSkinnedCaster(pass *gpu.RenderPass, pipe *gpu.Pipeline, mesh SkinnedDrawable, bones *GPUBoneTexture, model math3d.Mat4) bool {
	if s == nil || pass == nil || s.passDev == nil || !s.Valid() || pipe == nil || !pipe.Valid() || mesh == nil || !mesh.Valid() || !bones.Valid() {
		return false
	}
	if s.casterSlot >= s.maxCasters {
		return false
	}
	if pipe != s.curPipe {
		pass.SetPipeline(pipe)
		s.curPipe = pipe
	}
	offset := uint64(s.casterSlot) * s.casterAlign
	s.casterSlot++
	mvp := s.uniforms.LightViewProj.Mul(model)
	putMat4(s.casterScratch[:], &mvp)
	s.passDev.WriteBuffer(s.casterBuf, offset, s.casterScratch[:])
	pass.SetBindGroup(0, s.casterBG, uint32(offset))
	bones.Bind(pass, SkinGroup)
	mesh.Draw(pass)
	return true
}

// CascadeLayout returns c's group-0 cascade light_view_proj bind group layout for custom/skinned CSM depth pipelines such as [NewCascadedScalableSkinnedShadowPipeline].
func (c *CascadedShadowMap) CascadeLayout() *gpu.BindGroupLayout {
	if c == nil {
		return nil
	}
	return c.cascadeLayout
}

// DrawScalableSkinnedCaster records one GPU-skinned shadow caster inside an active [CascadedShadowMap.BeginCascadePass] render pass using pipe (created via [NewCascadedScalableSkinnedShadowPipeline]).
func (c *CascadedShadowMap) DrawScalableSkinnedCaster(pass *gpu.RenderPass, pipe *gpu.Pipeline, mesh SkinnedDrawable, bones *GPUBoneTexture, model math3d.Mat4) bool {
	if c == nil || pass == nil || !c.Valid() || pipe == nil || !pipe.Valid() || mesh == nil || !mesh.Valid() || !bones.Valid() {
		return false
	}
	var dynOffset uint32
	if model != (math3d.Mat4{}) && model != math3d.Mat4Identity() {
		off, ok := c.casterSlots[model]
		if !ok {
			if c.casterSlot >= c.maxCasters || c.dev == nil {
				return false
			}
			encodeMat4Into(c.matScratch[:], model)
			byteOff := uint64(c.casterSlot) * c.casterStride
			c.dev.WriteBuffer(c.casterBuf, byteOff, c.matScratch[:])
			off = uint32(byteOff)
			c.casterSlot++
			if finiteMat4(model) {
				c.casterSlots[model] = off
			}
		}
		dynOffset = off
	}
	if c.curPipe != pipe {
		pass.SetPipeline(pipe)
		pass.SetBindGroup(0, c.cascadeGroups[c.activeCascade])
		c.curPipe = pipe
	}
	pass.SetBindGroup(1, c.casterGroup, dynOffset)
	bones.Bind(pass, 2)
	mesh.Draw(pass)
	return true
}

// CasterLayout returns a's shadow-caster uniform bind group layout (@group(0) @binding(0) dynamic light_vp+model) for skinned spot-shadow pipelines such as [NewLocalScalableSkinnedShadowPipeline].
func (a *SpotShadowAtlas) CasterLayout() *gpu.BindGroupLayout {
	if a == nil {
		return nil
	}
	return a.res.casterLayout
}

// DrawScalableSkinnedCaster records one GPU-skinned shadow caster into the active tile pass started by [SpotShadowAtlas.BeginTilePass] using pipe (created via [NewLocalScalableSkinnedShadowPipeline]).
func (a *SpotShadowAtlas) DrawScalableSkinnedCaster(pass *gpu.RenderPass, pipe *gpu.Pipeline, mesh SkinnedDrawable, bones *GPUBoneTexture, model math3d.Mat4) bool {
	if a == nil || pass == nil || a.passDev == nil || !a.updated || !a.Valid() || pipe == nil || !pipe.Valid() || mesh == nil || !mesh.Valid() || !bones.Valid() {
		return false
	}
	tile := a.activeTile
	if tile >= a.uniforms.TileCount || tile >= MaxShadowedSpotLights {
		return false
	}
	if a.tileSlot[tile] >= a.cfg.MaxCasters {
		return false
	}
	if a.res.curPipe != pipe {
		pass.SetPipeline(pipe)
		a.res.curPipe = pipe
	}
	slot := tile*a.cfg.MaxCasters + a.tileSlot[tile]
	offset := uint64(slot) * localShadowCasterSlotStride
	encodeLocalShadowCaster(a.casterScratch[:], a.uniforms.Tiles[tile].ViewProj, model)
	a.passDev.WriteBuffer(a.res.casterBuf, offset, a.casterScratch[:])
	pass.SetBindGroup(0, a.res.casterGroup, uint32(offset))
	bones.Bind(pass, SkinGroup)
	mesh.Draw(pass)
	a.tileSlot[tile]++
	return true
}

// CasterLayout returns p's shadow-caster uniform bind group layout (@group(0) @binding(0) dynamic light_vp+model) for skinned point-shadow pipelines such as [NewLocalScalableSkinnedShadowPipeline].
func (p *PointShadowMap) CasterLayout() *gpu.BindGroupLayout {
	if p == nil {
		return nil
	}
	return p.res.casterLayout
}

// DrawScalableSkinnedCaster records one GPU-skinned shadow caster into the active face pass started by [PointShadowMap.BeginFacePass] using pipe (created via [NewLocalScalableSkinnedShadowPipeline]).
func (p *PointShadowMap) DrawScalableSkinnedCaster(pass *gpu.RenderPass, pipe *gpu.Pipeline, mesh SkinnedDrawable, bones *GPUBoneTexture, model math3d.Mat4) bool {
	if p == nil || pass == nil || p.passDev == nil || !p.updated || !p.Valid() || pipe == nil || !pipe.Valid() || mesh == nil || !mesh.Valid() || !bones.Valid() {
		return false
	}
	face := p.activeFace
	if p.faceSlot[face] >= p.cfg.MaxCasters {
		return false
	}
	if p.res.curPipe != pipe {
		pass.SetPipeline(pipe)
		p.res.curPipe = pipe
	}
	slot := uint32(face)*p.cfg.MaxCasters + p.faceSlot[face]
	offset := uint64(slot) * localShadowCasterSlotStride
	encodeLocalShadowCaster(p.casterScratch[:], p.faceViewProj[face], model)
	p.passDev.WriteBuffer(p.res.casterBuf, offset, p.casterScratch[:])
	pass.SetBindGroup(0, p.res.casterGroup, uint32(offset))
	bones.Bind(pass, SkinGroup)
	mesh.Draw(pass)
	p.faceSlot[face]++
	return true
}
