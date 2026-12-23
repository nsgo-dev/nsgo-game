package render3d

import (
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// Portable GPU morph target limits, uniform layouts, and bind group slots.
const (
	// MaxActiveMorphTargets is the maximum number of simultaneously non-zero morph
	// targets evaluated per draw in [GPUMorphTable] ([MorphWGSL]). 64 active targets
	// cover all 52 ARKit facial blendshapes simultaneously with headroom; when a mesh
	// has more than 64 non-zero weights at once, [GPUMorphTable.Update] selects the
	// 64 targets with largest absolute weight.
	MaxActiveMorphTargets = 64

	// morphActiveVec4Count is MaxActiveMorphTargets / 4 (16 vec4 lanes).
	morphActiveVec4Count = MaxActiveMorphTargets / 4

	// MorphUniformSize is the byte size of the [MorphUniforms] uniform block declared
	// by [MorphWGSL]: meta (16B) + 16 vec4<u32> target indices (256B) + 16 vec4<f32>
	// weights (256B) = 528 bytes.
	MorphUniformSize = 16 + morphActiveVec4Count*16 + morphActiveVec4Count*16

	// InstancedMorphUniformSize is the byte size of [InstancedMorphUniforms] declared
	// by [InstancedMorphWGSL]: two vec4<u32> metadata vectors (32 bytes).
	InstancedMorphUniformSize = 32

	// MorphGroup is the bind group index of a [GPUMorphTable], [GPUMorphSkinGroup],
	// or [InstancedMorphMesh] in standalone unlit pipelines ([NewGPUMorphMeshPipeline],
	// [NewGPUMorphSkinnedPipeline], [NewInstancedMorphMeshPipeline]) and depth-only
	// shadow caster pipelines ([NewMorphShadowPipeline], [NewMorphSkinnedShadowPipeline],
	// [NewInstancedMorphShadowPipeline]).
	MorphGroup = 1

	// LitPBRMorphGroup is the bind group index of a [GPUMorphTable],
	// [GPUMorphSkinGroup], or [InstancedMorphMesh] in lit PBR pipelines
	// ([NewLitPBRMorphPipeline], [NewLitPBRMorphSkinnedPipeline],
	// [NewLitPBRInstancedMorphPipeline]), after [CameraGroup], [LightGroup], and
	// [PBRDrawGroup].
	LitPBRMorphGroup = 3

	defaultMorphRingSlots  uint32 = 8
	unframedMaxMorphSlots  uint32 = 64
	defaultMorphTexMaxRow  uint32 = 2048
	defaultMorphInstCap           = 16
	defaultMorphInstStride        = 4 // initial ring multiplier for instanced morph updates
)

// morphCommonWGSL declares the portable texel coordinate and lane-extraction
// helpers shared by [MorphWGSL], [MorphSkinWGSL], and [InstancedMorphWGSL].
// Avoids dynamic vector component indexing for full WebGL 2 / GLES 3.0 / Metal /
// D3D11 / Vulkan / software GPU portability.
const morphCommonWGSL = `
fn morph_texel_coord(linear_idx: u32, tex_w: u32) -> vec2<i32> {
	return vec2<i32>(i32(linear_idx % tex_w), i32(linear_idx / tex_w));
}

fn morph_u32_lane(v: vec4<u32>, lane: u32) -> u32 {
	if (lane == 0u) {
		return v.x;
	}
	if (lane == 1u) {
		return v.y;
	}
	if (lane == 2u) {
		return v.z;
	}
	return v.w;
}

fn morph_f32_lane(v: vec4<f32>, lane: u32) -> f32 {
	if (lane == 0u) {
		return v.x;
	}
	if (lane == 1u) {
		return v.y;
	}
	if (lane == 2u) {
		return v.z;
	}
	return v.w;
}
`

const morphUniformStructWGSL = `struct MorphUniforms {
	meta: vec4<u32>,
	indices: array<vec4<u32>, 16>,
	weights: array<vec4<f32>, 16>,
}
`

const morphFunctionsWGSL = `
fn morph_position(base_pos: vec3<f32>, vertex_idx: u32) -> vec3<f32> {
	let active = morph.meta.z;
	if (active == 0u) {
		return base_pos;
	}
	let vcount = morph.meta.x;
	let tex_w = max(morph.meta.y, 1u);
	let stride = morph.meta.w & 7u;
	if (stride == 0u || vertex_idx >= vcount) {
		return base_pos;
	}
	var pos = base_pos;
	for (var i: u32 = 0u; i < active; i = i + 1u) {
		let g = i >> 2u;
		let lane = i & 3u;
		let ti = morph_u32_lane(morph.indices[g], lane);
		let w = morph_f32_lane(morph.weights[g], lane);
		let base_idx = (ti * vcount + vertex_idx) * stride;
		let d = textureLoad(morph_deltas, morph_texel_coord(base_idx, tex_w), 0).xyz;
		pos = pos + d * w;
	}
	return pos;
}

fn morph_normal(base_normal: vec3<f32>, vertex_idx: u32) -> vec3<f32> {
	let active = morph.meta.z;
	let norm_off = (morph.meta.w >> 3u) & 3u;
	if (active == 0u || norm_off == 0u) {
		return base_normal;
	}
	let vcount = morph.meta.x;
	let tex_w = max(morph.meta.y, 1u);
	let stride = morph.meta.w & 7u;
	if (stride == 0u || vertex_idx >= vcount) {
		return base_normal;
	}
	var nrm = base_normal;
	for (var i: u32 = 0u; i < active; i = i + 1u) {
		let g = i >> 2u;
		let lane = i & 3u;
		let ti = morph_u32_lane(morph.indices[g], lane);
		let w = morph_f32_lane(morph.weights[g], lane);
		let base_idx = (ti * vcount + vertex_idx) * stride + norm_off;
		let d = textureLoad(morph_deltas, morph_texel_coord(base_idx, tex_w), 0).xyz;
		nrm = nrm + d * w;
	}
	let len_sq = dot(nrm, nrm);
	if (len_sq > 1e-12) {
		return normalize(nrm);
	}
	return nrm;
}

fn morph_tangent(base_tangent: vec4<f32>, vertex_idx: u32) -> vec4<f32> {
	let active = morph.meta.z;
	let tan_off = (morph.meta.w >> 5u) & 3u;
	if (active == 0u || tan_off == 0u) {
		return base_tangent;
	}
	let vcount = morph.meta.x;
	let tex_w = max(morph.meta.y, 1u);
	let stride = morph.meta.w & 7u;
	if (stride == 0u || vertex_idx >= vcount) {
		return base_tangent;
	}
	var t = base_tangent.xyz;
	for (var i: u32 = 0u; i < active; i = i + 1u) {
		let g = i >> 2u;
		let lane = i & 3u;
		let ti = morph_u32_lane(morph.indices[g], lane);
		let w = morph_f32_lane(morph.weights[g], lane);
		let base_idx = (ti * vcount + vertex_idx) * stride + tan_off;
		let d = textureLoad(morph_deltas, morph_texel_coord(base_idx, tex_w), 0).xyz;
		t = t + d * w;
	}
	let len_sq = dot(t, t);
	if (len_sq > 1e-12) {
		return vec4<f32>(normalize(t), base_tangent.w);
	}
	return vec4<f32>(t, base_tangent.w);
}

fn morph_uv(base_uv: vec2<f32>, vertex_idx: u32) -> vec2<f32> {
	let active = morph.meta.z;
	let uv_off = (morph.meta.w >> 7u) & 3u;
	if (active == 0u || uv_off == 0u) {
		return base_uv;
	}
	let vcount = morph.meta.x;
	let tex_w = max(morph.meta.y, 1u);
	let stride = morph.meta.w & 7u;
	if (stride == 0u || vertex_idx >= vcount) {
		return base_uv;
	}
	var uv = base_uv;
	for (var i: u32 = 0u; i < active; i = i + 1u) {
		let g = i >> 2u;
		let lane = i & 3u;
		let ti = morph_u32_lane(morph.indices[g], lane);
		let w = morph_f32_lane(morph.weights[g], lane);
		let base_idx = (ti * vcount + vertex_idx) * stride + uv_off;
		let d = textureLoad(morph_deltas, morph_texel_coord(base_idx, tex_w), 0).xy;
		uv = uv + d * w;
	}
	return uv;
}
`

// MorphWGSLForGroup returns the portable WGSL morph declarations and helpers
// (`morph_position`, `morph_normal`, `morph_tangent`, and `morph_uv` for UV set 0) bound at @group(group):
// @binding(0) dynamic uniform MorphUniforms and @binding(1) texture_2d<f32>
// morph_deltas (sampled strictly via textureLoad).
func MorphWGSLForGroup(group uint32) string {
	return fmt.Sprintf(`%s
@group(%[2]d) @binding(0) var<uniform> morph: MorphUniforms;
@group(%[2]d) @binding(1) var morph_deltas: texture_2d<f32>;
%[3]s%[4]s`, morphUniformStructWGSL, group, morphCommonWGSL, morphFunctionsWGSL)
}

// MorphWGSL declares the portable morph delta texture and active-weight uniform
// block at [MorphGroup] (@group(1)), equal to MorphWGSLForGroup(MorphGroup).
const MorphWGSL = morphUniformStructWGSL + `
@group(1) @binding(0) var<uniform> morph: MorphUniforms;
@group(1) @binding(1) var morph_deltas: texture_2d<f32>;
` + morphCommonWGSL + morphFunctionsWGSL

const morphSkinFunctionsWGSL = `
fn morph_skin_position(base_pos: vec3<f32>, vertex_idx: u32, joints: vec4<u32>, weights: vec4<f32>) -> vec3<f32> {
	let morphed = morph_position(base_pos, vertex_idx);
	return skin_position(morphed, joints, weights);
}

fn morph_skin_normal(base_normal: vec3<f32>, vertex_idx: u32, joints: vec4<u32>, weights: vec4<f32>) -> vec3<f32> {
	let morphed = morph_normal(base_normal, vertex_idx);
	return skin_normal(morphed, joints, weights);
}
`

// MorphSkinWGSLForGroup returns combined GPU morph + skinning WGSL declarations
// bound in one group at @group(group) so lit PBR pipelines stay within WebGPU
// and WebGL 2's 4-bind-group limit:
//   - @binding(0) var<uniform> skin: SkinPalette
//   - @binding(1) var<uniform> morph: MorphUniforms (dynamic offset)
//   - @binding(2) var morph_deltas: texture_2d<f32>
//
// `morph_skin_position` and `morph_skin_normal` evaluate morph deltas FIRST and
// skeletal skinning SECOND, matching the glTF 2.0 specification.
func MorphSkinWGSLForGroup(group uint32) string {
	return fmt.Sprintf(`%s%s
@group(%[3]d) @binding(0) var<uniform> skin: SkinPalette;
@group(%[3]d) @binding(1) var<uniform> morph: MorphUniforms;
@group(%[3]d) @binding(2) var morph_deltas: texture_2d<f32>;
%[4]s%[5]s%[6]s%[7]s`, skinPaletteStructWGSL, morphUniformStructWGSL, group, morphCommonWGSL, morphFunctionsWGSL, skinFunctionsWGSL, morphSkinFunctionsWGSL)
}

// MorphSkinWGSL declares combined GPU morph + skinning bindings at [MorphGroup]
// (@group(1)), equal to MorphSkinWGSLForGroup(MorphGroup).
const MorphSkinWGSL = skinPaletteStructWGSL + morphUniformStructWGSL + `
@group(1) @binding(0) var<uniform> skin: SkinPalette;
@group(1) @binding(1) var<uniform> morph: MorphUniforms;
@group(1) @binding(2) var morph_deltas: texture_2d<f32>;
` + morphCommonWGSL + morphFunctionsWGSL + skinFunctionsWGSL + morphSkinFunctionsWGSL

const instancedMorphUniformStructWGSL = `struct InstancedMorphUniforms {
	meta: vec4<u32>,
	inst_meta: vec4<u32>,
}
`

const instancedMorphFunctionsWGSL = `
fn instanced_morph_position(base_pos: vec3<f32>, vertex_idx: u32, inst_idx: u32) -> vec3<f32> {
	let target_count = inst_morph.meta.z;
	let vcount = inst_morph.meta.x;
	let delta_tex_w = max(inst_morph.meta.y, 1u);
	let stride = inst_morph.meta.w & 7u;
	if (target_count == 0u || stride == 0u || vertex_idx >= vcount) {
		return base_pos;
	}
	let weight_tex_w = max(inst_morph.inst_meta.x, 1u);
	let texels_per_inst = inst_morph.inst_meta.y;
	let base_weight_texel = inst_morph.inst_meta.z;
	var pos = base_pos;
	for (var g: u32 = 0u; g < texels_per_inst; g = g + 1u) {
		let w_linear = base_weight_texel + inst_idx * texels_per_inst + g;
		let w4 = textureLoad(inst_morph_weights, morph_texel_coord(w_linear, weight_tex_w), 0);
		for (var lane: u32 = 0u; lane < 4u; lane = lane + 1u) {
			let ti = (g << 2u) + lane;
			if (ti >= target_count) {
				break;
			}
			let w = morph_f32_lane(w4, lane);
			if (w != 0.0) {
				let d_idx = (ti * vcount + vertex_idx) * stride;
				let d = textureLoad(morph_deltas, morph_texel_coord(d_idx, delta_tex_w), 0).xyz;
				pos = pos + d * w;
			}
		}
	}
	return pos;
}

fn instanced_morph_normal(base_normal: vec3<f32>, vertex_idx: u32, inst_idx: u32) -> vec3<f32> {
	let target_count = inst_morph.meta.z;
	let norm_off = (inst_morph.meta.w >> 3u) & 3u;
	let vcount = inst_morph.meta.x;
	let delta_tex_w = max(inst_morph.meta.y, 1u);
	let stride = inst_morph.meta.w & 7u;
	if (target_count == 0u || norm_off == 0u || stride == 0u || vertex_idx >= vcount) {
		return base_normal;
	}
	let weight_tex_w = max(inst_morph.inst_meta.x, 1u);
	let texels_per_inst = inst_morph.inst_meta.y;
	let base_weight_texel = inst_morph.inst_meta.z;
	var nrm = base_normal;
	var modified = false;
	for (var g: u32 = 0u; g < texels_per_inst; g = g + 1u) {
		let w_linear = base_weight_texel + inst_idx * texels_per_inst + g;
		let w4 = textureLoad(inst_morph_weights, morph_texel_coord(w_linear, weight_tex_w), 0);
		for (var lane: u32 = 0u; lane < 4u; lane = lane + 1u) {
			let ti = (g << 2u) + lane;
			if (ti >= target_count) {
				break;
			}
			let w = morph_f32_lane(w4, lane);
			if (w != 0.0) {
				let d_idx = (ti * vcount + vertex_idx) * stride + norm_off;
				let d = textureLoad(morph_deltas, morph_texel_coord(d_idx, delta_tex_w), 0).xyz;
				nrm = nrm + d * w;
				modified = true;
			}
		}
	}
	if (modified) {
		let len_sq = dot(nrm, nrm);
		if (len_sq > 1e-12) {
			return normalize(nrm);
		}
	}
	return nrm;
}

fn instanced_morph_tangent(base_tangent: vec4<f32>, vertex_idx: u32, inst_idx: u32) -> vec4<f32> {
	let target_count = inst_morph.meta.z;
	let tan_off = (inst_morph.meta.w >> 5u) & 3u;
	let vcount = inst_morph.meta.x;
	let delta_tex_w = max(inst_morph.meta.y, 1u);
	let stride = inst_morph.meta.w & 7u;
	if (target_count == 0u || tan_off == 0u || stride == 0u || vertex_idx >= vcount) {
		return base_tangent;
	}
	let weight_tex_w = max(inst_morph.inst_meta.x, 1u);
	let texels_per_inst = inst_morph.inst_meta.y;
	let base_weight_texel = inst_morph.inst_meta.z;
	var t = base_tangent.xyz;
	var modified = false;
	for (var g: u32 = 0u; g < texels_per_inst; g = g + 1u) {
		let w_linear = base_weight_texel + inst_idx * texels_per_inst + g;
		let w4 = textureLoad(inst_morph_weights, morph_texel_coord(w_linear, weight_tex_w), 0);
		for (var lane: u32 = 0u; lane < 4u; lane = lane + 1u) {
			let ti = (g << 2u) + lane;
			if (ti >= target_count) {
				break;
			}
			let w = morph_f32_lane(w4, lane);
			if (w != 0.0) {
				let d_idx = (ti * vcount + vertex_idx) * stride + tan_off;
				let d = textureLoad(morph_deltas, morph_texel_coord(d_idx, delta_tex_w), 0).xyz;
				t = t + d * w;
				modified = true;
			}
		}
	}
	if (modified) {
		let len_sq = dot(t, t);
		if (len_sq > 1e-12) {
			return vec4<f32>(normalize(t), base_tangent.w);
		}
	}
	return vec4<f32>(t, base_tangent.w);
}

fn instanced_morph_uv(base_uv: vec2<f32>, vertex_idx: u32, inst_idx: u32) -> vec2<f32> {
	let target_count = inst_morph.meta.z;
	let uv_off = (inst_morph.meta.w >> 7u) & 3u;
	let vcount = inst_morph.meta.x;
	let delta_tex_w = max(inst_morph.meta.y, 1u);
	let stride = inst_morph.meta.w & 7u;
	if (target_count == 0u || uv_off == 0u || stride == 0u || vertex_idx >= vcount) {
		return base_uv;
	}
	let weight_tex_w = max(inst_morph.inst_meta.x, 1u);
	let texels_per_inst = inst_morph.inst_meta.y;
	let base_weight_texel = inst_morph.inst_meta.z;
	var uv = base_uv;
	for (var g: u32 = 0u; g < texels_per_inst; g = g + 1u) {
		let w_linear = base_weight_texel + inst_idx * texels_per_inst + g;
		let w4 = textureLoad(inst_morph_weights, morph_texel_coord(w_linear, weight_tex_w), 0);
		for (var lane: u32 = 0u; lane < 4u; lane = lane + 1u) {
			let ti = (g << 2u) + lane;
			if (ti >= target_count) {
				break;
			}
			let w = morph_f32_lane(w4, lane);
			if (w != 0.0) {
				let d_idx = (ti * vcount + vertex_idx) * stride + uv_off;
				let d = textureLoad(morph_deltas, morph_texel_coord(d_idx, delta_tex_w), 0).xy;
				uv = uv + d * w;
			}
		}
	}
	return uv;
}

fn instanced_morph_transform_normal(model: mat4x4<f32>, n: vec3<f32>) -> vec3<f32> {
	let c0 = model[0].xyz;
	let c1 = model[1].xyz;
	let c2 = model[2].xyz;
	let cof0 = cross(c1, c2);
	let cof1 = cross(c2, c0);
	let cof2 = cross(c0, c1);
	let det = dot(c0, cof0);
	var out_n = (model * vec4<f32>(n, 0.0)).xyz;
	if (abs(det) > 1e-12) {
		out_n = (cof0 * n.x + cof1 * n.y + cof2 * n.z) / det;
	}
	let len_sq = dot(out_n, out_n);
	if (len_sq > 1e-12) {
		return normalize(out_n);
	}
	return out_n;
}

fn instanced_morph_srgb_to_linear_ch(c: f32) -> f32 {
	let v = clamp(c, 0.0, 1.0);
	if (v <= 0.04045) {
		return v / 12.92;
	}
	return pow((v + 0.055) / 1.055, 2.4);
}

fn instanced_morph_srgb_to_linear(rgb: vec3<f32>) -> vec3<f32> {
	return vec3<f32>(
		instanced_morph_srgb_to_linear_ch(rgb.x),
		instanced_morph_srgb_to_linear_ch(rgb.y),
		instanced_morph_srgb_to_linear_ch(rgb.z),
	);
}
`

// InstancedMorphWGSLForGroup returns instanced GPU morph declarations bound at
// @group(group):
//   - @binding(0) var<uniform> inst_morph: InstancedMorphUniforms (dynamic offset)
//   - @binding(1) var morph_deltas: texture_2d<f32>
//   - @binding(2) var inst_morph_weights: texture_2d<f32>
func InstancedMorphWGSLForGroup(group uint32) string {
	return fmt.Sprintf(`%s
@group(%[2]d) @binding(0) var<uniform> inst_morph: InstancedMorphUniforms;
@group(%[2]d) @binding(1) var morph_deltas: texture_2d<f32>;
@group(%[2]d) @binding(2) var inst_morph_weights: texture_2d<f32>;
%[3]s%[4]s`, instancedMorphUniformStructWGSL, group, morphCommonWGSL, instancedMorphFunctionsWGSL)
}

// InstancedMorphWGSL declares instanced GPU morph bindings at [MorphGroup]
// (@group(1)), equal to InstancedMorphWGSLForGroup(MorphGroup).
const InstancedMorphWGSL = instancedMorphUniformStructWGSL + `
@group(1) @binding(0) var<uniform> inst_morph: InstancedMorphUniforms;
@group(1) @binding(1) var morph_deltas: texture_2d<f32>;
@group(1) @binding(2) var inst_morph_weights: texture_2d<f32>;
` + morphCommonWGSL + instancedMorphFunctionsWGSL

const morphMeshVertexInWGSL = `
struct MorphMeshVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@builtin(vertex_index) vertex_idx: u32,
}
`

const morphSkinnedVertexInWGSL = `
struct MorphSkinnedVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) joints: vec4<u32>,
	@location(4) weights: vec4<f32>,
	@builtin(vertex_index) vertex_idx: u32,
}
`

const instancedMorphVertexInWGSL = `
struct InstancedMorphVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) model0: vec4<f32>,
	@location(4) model1: vec4<f32>,
	@location(5) model2: vec4<f32>,
	@location(6) model3: vec4<f32>,
	@location(7) color: vec4<f32>,
	@location(8) custom: vec4<f32>,
	@builtin(vertex_index) vertex_idx: u32,
	@builtin(instance_index) instance_idx: u32,
}
`

// morphViewShadeFragmentWGSL matches SkinnedMeshWGSL's view-aligned shading so
// GPU-morphed and CPU-morphed renders can be compared pixel-for-pixel.
const morphViewShadeFragmentWGSL = `
@fragment
fn fs_main(in: MorphVertexOut) -> @location(0) vec4<f32> {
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

// GPUMorphMeshWGSL is the ready-to-use unlit WGSL module compiled by
// [NewGPUMorphMeshPipeline]. It binds [CameraBuffer] at [CameraGroup] (0) and
// [GPUMorphTable] at [MorphGroup] (1), evaluates morph targets in the vertex
// shader, and shades with view-aligned normal coloring matching [SkinnedMeshWGSL].
const GPUMorphMeshWGSL = CameraWGSL + "\n" + MorphWGSL + morphMeshVertexInWGSL + `
struct MorphVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

@vertex
fn vs_main(in: MorphMeshVertexIn) -> MorphVertexOut {
	var out: MorphVertexOut;
	let world_pos = morph_position(in.pos, in.vertex_idx);
	let world_nrm = morph_normal(in.normal, in.vertex_idx);
	out.clip = camera.view_proj * vec4<f32>(world_pos, 1.0);
	out.world = world_pos;
	out.normal = world_nrm;
	out.uv = morph_uv(in.uv, in.vertex_idx);
	return out;
}
` + morphViewShadeFragmentWGSL

// litPBRMorphPreludeWGSL is [LitPBRWGSL]'s declarations with [GPUMorphTable]
// bound at [LitPBRMorphGroup] (group 3).
const litPBRMorphPreludeWGSL = litPBRDeclarationsWGSL + "\n" + morphUniformStructWGSL + `
@group(3) @binding(0) var<uniform> morph: MorphUniforms;
@group(3) @binding(1) var morph_deltas: texture_2d<f32>;
` + morphCommonWGSL + morphFunctionsWGSL + morphMeshVertexInWGSL + `
@vertex
fn vs_main(in: MorphMeshVertexIn) -> PBRVertexOut {
	var out: PBRVertexOut;
	let morphed = morph_position(in.pos, in.vertex_idx);
	let morphed_nrm = morph_normal(in.normal, in.vertex_idx);
	let world = pbr_draw.model * vec4<f32>(morphed, 1.0);
	out.clip = pbr_apply_depth_layer(camera.view_proj * world, camera.proj, bitcast<f32>(pbr_draw.visibility.w));
	out.world_pos = world.xyz;
	out.world_normal = (pbr_draw.normal_matrix * vec4<f32>(morphed_nrm, 0.0)).xyz;
	return out;
}
`

// LitPBRMorphWGSL is [LitPBRWGSL] with GPU vertex-shader morph evaluation at
// [LitPBRMorphGroup] (group 3). Compiled by [NewLitPBRMorphPipeline].
const LitPBRMorphWGSL = litPBRMorphPreludeWGSL + litPBRFragmentHeadWGSL + litPBRSRGBEndingWGSL

const litPBRMorphLinearWGSL = litPBRMorphPreludeWGSL + litPBRFragmentHeadWGSL + `	return vec4<f32>(lit, pbr_draw.base_color.a);
}
`

// GPUMorphSkinnedWGSL is the ready-to-use unlit WGSL module compiled by
// [NewGPUMorphSkinnedPipeline]. It binds [CameraBuffer] at [CameraGroup] (0)
// and [GPUMorphSkinGroup] at [MorphGroup] (1), applying morph deltas FIRST and
// skeletal skinning SECOND (glTF 2.0 specification order).
const GPUMorphSkinnedWGSL = CameraWGSL + "\n" + MorphSkinWGSL + morphSkinnedVertexInWGSL + `
struct MorphVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

@vertex
fn vs_main(in: MorphSkinnedVertexIn) -> MorphVertexOut {
	var out: MorphVertexOut;
	let world_pos = morph_skin_position(in.pos, in.vertex_idx, in.joints, in.weights);
	let world_nrm = morph_skin_normal(in.normal, in.vertex_idx, in.joints, in.weights);
	out.clip = camera.view_proj * vec4<f32>(world_pos, 1.0);
	out.world = world_pos;
	out.normal = world_nrm;
	out.uv = morph_uv(in.uv, in.vertex_idx);
	return out;
}
` + morphViewShadeFragmentWGSL

const litPBRMorphSkinnedPreludeWGSL = litPBRDeclarationsWGSL + "\n" + skinPaletteStructWGSL + morphUniformStructWGSL + `
@group(3) @binding(0) var<uniform> skin: SkinPalette;
@group(3) @binding(1) var<uniform> morph: MorphUniforms;
@group(3) @binding(2) var morph_deltas: texture_2d<f32>;
` + morphCommonWGSL + morphFunctionsWGSL + skinFunctionsWGSL + morphSkinFunctionsWGSL + morphSkinnedVertexInWGSL + `
@vertex
fn vs_main(in: MorphSkinnedVertexIn) -> PBRVertexOut {
	var out: PBRVertexOut;
	let skinned = morph_skin_position(in.pos, in.vertex_idx, in.joints, in.weights);
	let skinned_nrm = morph_skin_normal(in.normal, in.vertex_idx, in.joints, in.weights);
	let world = pbr_draw.model * vec4<f32>(skinned, 1.0);
	out.clip = pbr_apply_depth_layer(camera.view_proj * world, camera.proj, bitcast<f32>(pbr_draw.visibility.w));
	out.world_pos = world.xyz;
	out.world_normal = (pbr_draw.normal_matrix * vec4<f32>(skinned_nrm, 0.0)).xyz;
	return out;
}
`

// LitPBRMorphSkinnedWGSL is [LitPBRWGSL] with combined GPU morph + skinning at
// [LitPBRMorphGroup] (group 3), evaluating morph deltas before skeletal skinning
// (glTF 2.0 order). Compiled by [NewLitPBRMorphSkinnedPipeline].
const LitPBRMorphSkinnedWGSL = litPBRMorphSkinnedPreludeWGSL + litPBRFragmentHeadWGSL + litPBRSRGBEndingWGSL

const litPBRMorphSkinnedLinearWGSL = litPBRMorphSkinnedPreludeWGSL + litPBRFragmentHeadWGSL + `	return vec4<f32>(lit, pbr_draw.base_color.a);
}
`

// InstancedMorphMeshWGSL is the ready-to-use unlit WGSL module compiled by
// [NewInstancedMorphMeshPipeline]. It binds [CameraBuffer] at [CameraGroup] (0)
// and [InstancedMorphMesh] at [MorphGroup] (1), evaluates independent per-instance
// morph weights via @builtin(instance_index), transforms each instance by its
// [InstancedMeshLayout] model matrix, and multiplies view-aligned normal shading
// by the instance color.
const InstancedMorphMeshWGSL = CameraWGSL + "\n" + InstancedMorphWGSL + instancedMorphVertexInWGSL + `
struct InstancedMorphVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) color: vec4<f32>,
}

@vertex
fn vs_main(in: InstancedMorphVertexIn) -> InstancedMorphVertexOut {
	var out: InstancedMorphVertexOut;
	let model = mat4x4<f32>(in.model0, in.model1, in.model2, in.model3);
	let morphed_pos = instanced_morph_position(in.pos, in.vertex_idx, in.instance_idx);
	let morphed_nrm = instanced_morph_normal(in.normal, in.vertex_idx, in.instance_idx);
	let world = model * vec4<f32>(morphed_pos, 1.0);
	out.clip = camera.view_proj * world;
	out.world = world.xyz;
	out.normal = instanced_morph_transform_normal(model, morphed_nrm);
	out.color = in.color;
	return out;
}

@fragment
fn fs_main(in: InstancedMorphVertexOut) -> @location(0) vec4<f32> {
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
	let base = vec3<f32>(0.55 + 0.25 * n.x, 0.55 + 0.25 * n.y, 0.6 + 0.25 * n.z) * in.color.rgb;
	return vec4<f32>(base * shade, in.color.a);
}
`

const litPBRInstancedMorphPreludeWGSL = CameraWGSL + LightWGSL + pbrDepthLayerHelperWGSL + renderStateHelpersWGSL + `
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

struct PBRVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world_pos: vec3<f32>,
	@location(1) world_normal: vec3<f32>,
	@location(2) color: vec4<f32>,
}
` + "\n" + instancedMorphUniformStructWGSL + `
@group(3) @binding(0) var<uniform> inst_morph: InstancedMorphUniforms;
@group(3) @binding(1) var morph_deltas: texture_2d<f32>;
@group(3) @binding(2) var inst_morph_weights: texture_2d<f32>;
` + morphCommonWGSL + instancedMorphFunctionsWGSL + instancedMorphVertexInWGSL + `
@vertex
fn vs_main(in: InstancedMorphVertexIn) -> PBRVertexOut {
	var out: PBRVertexOut;
	let inst_model = mat4x4<f32>(in.model0, in.model1, in.model2, in.model3);
	let model = pbr_draw.model * inst_model;
	let morphed_pos = instanced_morph_position(in.pos, in.vertex_idx, in.instance_idx);
	let morphed_nrm = instanced_morph_normal(in.normal, in.vertex_idx, in.instance_idx);
	let world = model * vec4<f32>(morphed_pos, 1.0);
	out.clip = pbr_apply_depth_layer(camera.view_proj * world, camera.proj, bitcast<f32>(pbr_draw.visibility.w));
	out.world_pos = world.xyz;
	out.world_normal = instanced_morph_transform_normal(model, morphed_nrm);
	out.color = vec4<f32>(instanced_morph_srgb_to_linear(in.color.rgb), in.color.a);
	return out;
}
`

// LitPBRInstancedMorphWGSL is [LitPBRWGSL] with instanced GPU morph targets at
// [LitPBRMorphGroup] (group 3), evaluating independent per-instance morph weights
// and per-instance transforms/colors in a single instanced draw call.
const LitPBRInstancedMorphWGSL = litPBRInstancedMorphPreludeWGSL + litPBRColoredFragmentHeadWGSL + `	var out_srgb = linear_to_srgb(lit);
` + litPBRDitherWGSL + `	return vec4<f32>(out_srgb, pbr_draw.base_color.a * in.color.a);
}
`

const litPBRInstancedMorphLinearWGSL = litPBRInstancedMorphPreludeWGSL + litPBRColoredFragmentHeadWGSL + `	return vec4<f32>(lit, pbr_draw.base_color.a * in.color.a);
}
`

// MorphShadowDepthWGSL is the depth-only shadow caster vertex shader for rigid
// GPU-morphed meshes: @group(0) @binding(0) is ShadowCasterUniform (light_mvp),
// @group(1) is [GPUMorphTable]. Entry point: "vs_shadow".
const MorphShadowDepthWGSL = `struct ShadowCasterUniform {
	light_mvp: mat4x4<f32>,
}

@group(0) @binding(0) var<uniform> shadow_caster: ShadowCasterUniform;
` + "\n" + MorphWGSL + `
struct MorphShadowVertexIn {
	@location(0) pos: vec3<f32>,
	@builtin(vertex_index) vertex_idx: u32,
}

@vertex
fn vs_shadow(in: MorphShadowVertexIn) -> @builtin(position) vec4<f32> {
	let morphed = morph_position(in.pos, in.vertex_idx);
	return shadow_caster.light_mvp * vec4<f32>(morphed, 1.0);
}
`

// MorphSkinnedShadowDepthWGSL is the depth-only shadow caster vertex shader for
// combined GPU-morphed + skinned meshes: @group(0) @binding(0) is
// ShadowCasterUniform (light_mvp), @group(1) is [GPUMorphSkinGroup]. Evaluates
// morph deltas FIRST and skeletal skinning SECOND. Entry point: "vs_shadow".
const MorphSkinnedShadowDepthWGSL = `struct ShadowCasterUniform {
	light_mvp: mat4x4<f32>,
}

@group(0) @binding(0) var<uniform> shadow_caster: ShadowCasterUniform;
` + "\n" + MorphSkinWGSL + `
struct MorphSkinnedShadowVertexIn {
	@location(0) pos: vec3<f32>,
	@location(3) joints: vec4<u32>,
	@location(4) weights: vec4<f32>,
	@builtin(vertex_index) vertex_idx: u32,
}

@vertex
fn vs_shadow(in: MorphSkinnedShadowVertexIn) -> @builtin(position) vec4<f32> {
	let skinned = morph_skin_position(in.pos, in.vertex_idx, in.joints, in.weights);
	return shadow_caster.light_mvp * vec4<f32>(skinned, 1.0);
}
`

// InstancedMorphShadowDepthWGSL is the depth-only shadow caster vertex shader
// for [InstancedMorphMesh]: @group(0) @binding(0) is ShadowCasterUniform
// (light_mvp), @group(1) is [InstancedMorphMesh]. Entry point: "vs_shadow".
const InstancedMorphShadowDepthWGSL = `struct ShadowCasterUniform {
	light_mvp: mat4x4<f32>,
}

@group(0) @binding(0) var<uniform> shadow_caster: ShadowCasterUniform;
` + "\n" + InstancedMorphWGSL + `
struct InstancedMorphShadowVertexIn {
	@location(0) pos: vec3<f32>,
	@location(3) model0: vec4<f32>,
	@location(4) model1: vec4<f32>,
	@location(5) model2: vec4<f32>,
	@location(6) model3: vec4<f32>,
	@builtin(vertex_index) vertex_idx: u32,
	@builtin(instance_index) instance_idx: u32,
}

@vertex
fn vs_shadow(in: InstancedMorphShadowVertexIn) -> @builtin(position) vec4<f32> {
	let model = mat4x4<f32>(in.model0, in.model1, in.model2, in.model3);
	let morphed = instanced_morph_position(in.pos, in.vertex_idx, in.instance_idx);
	return shadow_caster.light_mvp * (model * vec4<f32>(morphed, 1.0));
}
`

func alignedMorphUniformStride(dev *gpu.Device, minSize uint64) uint64 {
	align := uint64(256)
	if dev != nil {
		if lim := uint64(dev.Limits().MinUniformBufferAlignment); lim > align {
			align = lim
		}
	}
	return ((minSize + align - 1) / align) * align
}

func morphRunInScope(s *core.Scope, fn func()) {
	if s == nil {
		fn()
		return
	}
	s.Run(fn)
}

func morphChildScope(parent *core.Scope) *core.Scope {
	if parent == nil {
		return nil
	}
	var child *core.Scope
	parent.Run(func() {
		child = parent.Child()
	})
	return child
}

func morphTrackInScope(s *core.Scope, res GPUResource) uint64 {
	var id uint64
	morphRunInScope(s, func() {
		id = trackGPUResource(s, res)
	})
	return id
}

func morphRegisterCleanup(cx *core.Scope, fn func()) {
	if cx == nil {
		return
	}
	cx.Run(func() {
		cx.Cleanup(fn)
	})
}

func checkMorphScopeAndDevice(cx *core.Scope, dev *gpu.Device) error {
	if cx != nil && cx.Disposed() {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: owning scope is disposed"}
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	return nil
}

// MorphBindGroupLayout creates the canonical bind group layout for [GPUMorphTable]
// ([MorphWGSL]): binding 0 = dynamic vertex uniform buffer ([MorphUniformSize]),
// binding 1 = vertex texture_2d<f32> (FormatRGBA32Float delta table).
func MorphBindGroupLayout(cx *core.Scope, dev *gpu.Device) (*gpu.BindGroupLayout, error) {
	if err := checkMorphScopeAndDevice(cx, dev); err != nil {
		return nil, err
	}
	var (
		layout *gpu.BindGroupLayout
		err    error
	)
	morphRunInScope(cx, func() {
		layout, err = dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
			Label: "render3d.morph.layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageVertex, Type: gpu.BindingUniform, HasDynamicOffset: true},
				{Binding: 1, Visibility: gpu.StageVertex, Type: gpu.BindingTexture},
			},
		})
	})
	return layout, err
}

// MorphSkinBindGroupLayout creates the canonical combined bind group layout for
// [GPUMorphSkinGroup] ([MorphSkinWGSL]):
//   - binding 0 = vertex uniform buffer ([SkinUniformSize])
//   - binding 1 = dynamic vertex uniform buffer ([MorphUniformSize])
//   - binding 2 = vertex texture_2d<f32> (FormatRGBA32Float delta table)
func MorphSkinBindGroupLayout(cx *core.Scope, dev *gpu.Device) (*gpu.BindGroupLayout, error) {
	if err := checkMorphScopeAndDevice(cx, dev); err != nil {
		return nil, err
	}
	var (
		layout *gpu.BindGroupLayout
		err    error
	)
	morphRunInScope(cx, func() {
		layout, err = dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
			Label: "render3d.morph_skin.layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageVertex, Type: gpu.BindingUniform},
				{Binding: 1, Visibility: gpu.StageVertex, Type: gpu.BindingUniform, HasDynamicOffset: true},
				{Binding: 2, Visibility: gpu.StageVertex, Type: gpu.BindingTexture},
			},
		})
	})
	return layout, err
}

// InstancedMorphBindGroupLayout creates the canonical bind group layout for
// [InstancedMorphMesh] ([InstancedMorphWGSL]):
//   - binding 0 = dynamic vertex uniform buffer ([InstancedMorphUniformSize])
//   - binding 1 = vertex texture_2d<f32> (FormatRGBA32Float delta table)
//   - binding 2 = vertex texture_2d<f32> (FormatRGBA32Float per-instance weight table)
func InstancedMorphBindGroupLayout(cx *core.Scope, dev *gpu.Device) (*gpu.BindGroupLayout, error) {
	if err := checkMorphScopeAndDevice(cx, dev); err != nil {
		return nil, err
	}
	var (
		layout *gpu.BindGroupLayout
		err    error
	)
	morphRunInScope(cx, func() {
		layout, err = dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
			Label: "render3d.instanced_morph.layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageVertex, Type: gpu.BindingUniform, HasDynamicOffset: true},
				{Binding: 1, Visibility: gpu.StageVertex, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageVertex, Type: gpu.BindingTexture},
			},
		})
	})
	return layout, err
}

// MorphTableOptions configures [NewGPUMorphTable].
type MorphTableOptions struct {
	// Label names GPU resources in capture tools and [Resources] reports.
	Label string
	// InitialRingSlots sets the initial dynamic-offset uniform ring capacity for
	// multiple weight updates within one command encoder. Zero defaults to 8.
	InitialRingSlots uint32
	// Retained keeps CPU shadow copies of the immutable delta texture and active
	// uniform ring so NSGo restores them automatically after GPU device loss.
	Retained bool
}

type retiredMorphRing struct {
	scope   *core.Scope
	buf     *gpu.Buffer
	bg      *gpu.BindGroup
	trackID uint64
}

func (r *retiredMorphRing) close() error {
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
	disposeScope(r.scope)
	r.scope = nil
	return err
}

// GPUMorphTable packs immutable per-vertex morph target deltas (positions,
// optional normals, optional tangents, and optional UV set 0 deltas) into a 2D
// [gpu.FormatRGBA32Float] texture sampled via WGSL textureLoad, paired with a
// dynamic-offset active weight uniform ring buffer ([MorphUniformSize] = 528B).
//
// Updating morph weights via [GPUMorphTable.SetWeights] + [GPUMorphTable.Update]
// uploads only the compact active-weight uniform slot—never re-uploading vertex
// buffers. Call [GPUMorphTable.BeginFrame] once per frame to reset the dynamic
// ring cursor and release any older ring buffers retired during mid-encoder growth.
type GPUMorphTable struct {
	ownerScope *core.Scope
	baseScope  *core.Scope
	dev        *gpu.Device
	label      string
	retained   bool
	closed     bool

	vertexCount       uint32
	targetCount       int
	strideTexels      uint32 // 1 to 4
	normOffset        uint32 // 0 if absent, else 1
	tanOffset         uint32 // 0 if absent, else 1 or 2
	hasNormals        bool
	hasTangents       bool
	targetHasNormals  []bool
	targetHasTangents []bool
	// uvOffset is the texel of a vertex's UV set 0 delta, 0 when no target has one, and targetHasTexCoords which targets do.
	uvOffset           uint32
	targetHasTexCoords []bool

	deltaTex     *gpu.Texture
	deltaTexW    uint32
	deltaTexH    uint32
	deltaTrackID uint64
	layout       *gpu.BindGroupLayout

	ringScope   *core.Scope
	ringBuf     *gpu.Buffer
	ringBG      *gpu.BindGroup
	ringTrackID uint64
	ringGen     uint64
	ringStride  uint64
	ringCap     uint32
	ringSlot    uint32
	slotWritten bool
	frameStart  bool
	frameReset  bool
	retired     []retiredMorphRing

	weights       []float32
	activeCount   int
	dirty         bool
	weightUploads uint64
	scratch       [MorphUniformSize]byte
}

// NewGPUMorphTable validates m, packs its immutable morph target deltas into a
// 2D FormatRGBA32Float texture on dev, and initializes a dynamic-offset
// weight uniform ring owned by cx.
//
// It returns gpu.ErrUnsupported when dev.SupportsFormat(gpu.FormatRGBA32Float) is false, which NSGo currently reports on every backend except Vulkan and the software device; use the CPU [GPUMorphMesh] there.
func NewGPUMorphTable(cx *core.Scope, dev *gpu.Device, m MorphMesh, opts MorphTableOptions) (*GPUMorphTable, error) {
	if err := m.Validate(); err != nil {
		return nil, err
	}
	if err := checkMorphScopeAndDevice(cx, dev); err != nil {
		return nil, err
	}
	if !dev.SupportsFormat(gpu.FormatRGBA32Float) {
		return nil, gpu.Error{Code: gpu.ErrUnsupported, Message: "render3d: device does not support FormatRGBA32Float for GPU morph table"}
	}

	label := opts.Label
	if label == "" {
		label = "render3d.morph"
	}
	ringSlots := opts.InitialRingSlots
	if ringSlots == 0 {
		ringSlots = defaultMorphRingSlots
	}
	ringStride := alignedMorphUniformStride(dev, MorphUniformSize)

	vCount := len(m.Base.Positions)
	tCount := len(m.Targets)
	baseHasNormals := len(m.Base.Normals) == vCount
	baseHasTangents := len(m.Base.Tangents) == vCount

	targetHasNormals := make([]bool, tCount)
	targetHasTangents := make([]bool, tCount)
	targetHasTexCoords := make([]bool, tCount)
	anyTexCoords := false
	anyNormals := false
	anyTangents := false
	for ti, tgt := range m.Targets {
		if baseHasNormals && len(tgt.Normals) == vCount {
			targetHasNormals[ti] = true
			anyNormals = true
		}
		if len(tgt.Tangents) == vCount {
			targetHasTangents[ti] = true
			anyTangents = true
		}
		if len(m.Base.UVs) == vCount && len(tgt.TexCoords) > 0 && len(tgt.TexCoords[0]) == vCount {
			targetHasTexCoords[ti] = true
			anyTexCoords = true
		}
	}
	_ = baseHasTangents

	strideTexels := uint32(1)
	var normOff, tanOff uint32
	if anyNormals {
		normOff = strideTexels
		strideTexels++
	}
	if anyTangents {
		tanOff = strideTexels
		strideTexels++
	}
	var uvOff uint32
	if anyTexCoords {
		uvOff = strideTexels
		strideTexels++
	}

	maxDim := dev.Limits().MaxTextureDimension2D
	if maxDim == 0 {
		maxDim = defaultMorphTexMaxRow
	}
	totalTexels := uint64(tCount) * uint64(vCount) * uint64(strideTexels)
	texW, texH, err := chooseMorphDeltaDims(totalTexels, maxDim)
	if err != nil {
		return nil, err
	}

	t := &GPUMorphTable{
		ownerScope:        cx,
		baseScope:         morphChildScope(cx),
		dev:               dev,
		label:             label,
		retained:          opts.Retained,
		vertexCount:       uint32(vCount),
		targetCount:       tCount,
		strideTexels:      strideTexels,
		normOffset:        normOff,
		tanOffset:         tanOff,
		hasNormals:        anyNormals,
		hasTangents:       anyTangents,
		targetHasNormals:  targetHasNormals,
		targetHasTangents: targetHasTangents,
		deltaTexW:         texW,
		deltaTexH:         texH,
		ringStride:        ringStride,
		weights:           make([]float32, tCount),
	}
	copy(t.weights, m.Weights)
	t.uvOffset, t.targetHasTexCoords = uvOff, targetHasTexCoords

	ok := false
	defer func() {
		if !ok {
			_ = t.Close()
		}
	}()

	morphRunInScope(t.baseScope, func() {
		t.deltaTex, err = dev.CreateTexture(t.baseScope, gpu.TextureDesc{
			Label:    label + ".deltas",
			Width:    texW,
			Height:   texH,
			Format:   gpu.FormatRGBA32Float,
			Usage:    gpu.TextureSampled | gpu.TextureCopyDst,
			Retained: opts.Retained,
		})
	})
	if err != nil {
		return nil, err
	}
	deltaBytes := packMorphDeltaTexels(m.Targets, vCount, strideTexels, normOff, tanOff, uvOff, texW, texH)
	dev.WriteTexture(t.deltaTex, gpu.TextureCopy{Texture: t.deltaTex}, deltaBytes, gpu.DataLayout{
		BytesPerRow:  texW * 16,
		RowsPerImage: texH,
	})
	t.deltaTrackID = morphTrackInScope(t.baseScope, GPUResource{
		Label:  label + ".deltas",
		Kind:   GPUResourceTexture,
		Bytes:  uint64(texW) * uint64(texH) * 16,
		Format: gpu.FormatRGBA32Float.String(),
		Owner:  "morph_gpu",
	})

	t.layout, err = MorphBindGroupLayout(t.baseScope, dev)
	if err != nil {
		return nil, err
	}

	t.encodeUniforms()
	if err := t.allocRing(dev, uint64(ringSlots), t.scratch[:]); err != nil {
		return nil, err
	}
	t.slotWritten = true

	morphRegisterCleanup(cx, func() {
		_ = t.Close()
	})

	ok = true
	return t, nil
}

func chooseMorphDeltaDims(totalTexels uint64, maxDim uint32) (uint32, uint32, error) {
	if totalTexels == 0 {
		return 1, 1, nil
	}
	maxCap := uint64(maxDim) * uint64(maxDim)
	if totalTexels > maxCap || totalTexels > math.MaxUint32 {
		return 0, 0, fmt.Errorf("%w: morph delta table requires %d texels, exceeding device MaxTextureDimension2D %d (%d texels)", ErrInvalidMesh, totalTexels, maxDim, maxCap)
	}
	prefW := min(maxDim, defaultMorphTexMaxRow)
	if totalTexels <= uint64(prefW) {
		return uint32(totalTexels), 1, nil
	}
	texW := prefW
	texH := (totalTexels + uint64(texW) - 1) / uint64(texW)
	if texH > uint64(maxDim) {
		texW = maxDim
		texH = (totalTexels + uint64(texW) - 1) / uint64(texW)
	}
	return texW, uint32(texH), nil
}

func packMorphDeltaTexels(targets []MorphTarget, vCount int, stride, normOff, tanOff, uvOff, texW, texH uint32) []byte {
	out := make([]byte, uint64(texW)*uint64(texH)*16)
	putTexel := func(linear uint64, v math3d.Vec3) {
		off := linear * 16
		binary.LittleEndian.PutUint32(out[off+0:], math.Float32bits(v.X))
		binary.LittleEndian.PutUint32(out[off+4:], math.Float32bits(v.Y))
		binary.LittleEndian.PutUint32(out[off+8:], math.Float32bits(v.Z))
	}
	for ti, tgt := range targets {
		baseTarget := uint64(ti) * uint64(vCount)
		if len(tgt.Positions) == vCount {
			for vi, d := range tgt.Positions {
				putTexel((baseTarget+uint64(vi))*uint64(stride), d)
			}
		}
		if normOff != 0 && len(tgt.Normals) == vCount {
			for vi, d := range tgt.Normals {
				putTexel((baseTarget+uint64(vi))*uint64(stride)+uint64(normOff), d)
			}
		}
		if tanOff != 0 && len(tgt.Tangents) == vCount {
			for vi, d := range tgt.Tangents {
				putTexel((baseTarget+uint64(vi))*uint64(stride)+uint64(tanOff), d)
			}
		}
		if uvOff != 0 && len(tgt.TexCoords) > 0 && len(tgt.TexCoords[0]) == vCount {
			for vi, d := range tgt.TexCoords[0] {
				putTexel((baseTarget+uint64(vi))*uint64(stride)+uint64(uvOff), math3d.Vec3{X: d.X, Y: d.Y})
			}
		}
	}
	return out
}

func (t *GPUMorphTable) allocRing(dev *gpu.Device, slots uint64, initial []byte) error {
	if slots == 0 || slots > math.MaxUint32 || slots > math.MaxUint64/t.ringStride {
		return fmt.Errorf("%w: morph uniform ring slot count %d overflows buffer limits", ErrInvalidMesh, slots)
	}
	bufSize := t.ringStride * slots
	if bufSize > math.MaxUint32 {
		return fmt.Errorf("%w: morph uniform ring size %d exceeds dynamic offset limit", ErrInvalidMesh, bufSize)
	}
	if lim := dev.Limits().MaxBufferSize; lim > 0 && bufSize > lim {
		return fmt.Errorf("%w: morph uniform ring size %d exceeds MaxBufferSize %d", ErrInvalidMesh, bufSize, lim)
	}
	ringScope := morphChildScope(t.baseScope)
	var data []byte
	if len(initial) > 0 {
		data = make([]byte, bufSize)
		copy(data, initial)
	}
	var (
		buf *gpu.Buffer
		bg  *gpu.BindGroup
		err error
	)
	morphRunInScope(ringScope, func() {
		buf, err = dev.CreateBuffer(ringScope, gpu.BufferDesc{
			Label:    t.label + ".weights",
			Size:     bufSize,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Data:     data,
			Retained: t.retained,
		})
	})
	if err != nil {
		disposeScope(ringScope)
		return err
	}
	morphRunInScope(ringScope, func() {
		bg, err = dev.CreateBindGroupDesc(ringScope, gpu.BindGroupDesc{
			Label:  t.label + ".bg",
			Layout: t.layout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: buf, Size: MorphUniformSize},
				{Binding: 1, Texture: t.deltaTex},
			},
		})
	})
	if err != nil {
		_ = buf.Close()
		disposeScope(ringScope)
		return err
	}
	trackID := morphTrackInScope(ringScope, GPUResource{
		Label: t.label + ".weights",
		Kind:  GPUResourceBuffer,
		Bytes: buf.Size(),
		Owner: "morph_gpu",
	})

	if t.ringBuf != nil || t.ringBG != nil {
		t.retired = append(t.retired, retiredMorphRing{
			scope:   t.ringScope,
			buf:     t.ringBuf,
			bg:      t.ringBG,
			trackID: t.ringTrackID,
		})
	}
	t.ringScope = ringScope
	t.ringBuf = buf
	t.ringBG = bg
	t.ringTrackID = trackID
	t.ringCap = uint32(slots)
	t.ringSlot = 0
	t.ringGen++
	return nil
}

type activeMorphEntry struct {
	index  uint32
	weight float32
	absW   float32
}

func (t *GPUMorphTable) encodeUniforms() {
	var all [MaxActiveMorphTargets]activeMorphEntry
	var overflow []activeMorphEntry
	count := 0
	for i, w := range t.weights {
		if w == 0 {
			continue
		}
		entry := activeMorphEntry{index: uint32(i), weight: w, absW: float32(math.Abs(float64(w)))}
		if overflow != nil {
			overflow = append(overflow, entry)
		} else if count < MaxActiveMorphTargets {
			all[count] = entry
			count++
		} else {
			overflow = make([]activeMorphEntry, MaxActiveMorphTargets+1, len(t.weights))
			copy(overflow, all[:])
			overflow[MaxActiveMorphTargets] = entry
		}
	}

	var active []activeMorphEntry
	if overflow != nil {
		slices.SortFunc(overflow, func(a, b activeMorphEntry) int {
			if c := cmp.Compare(b.absW, a.absW); c != 0 {
				return c
			}
			return cmp.Compare(a.index, b.index)
		})
		active = overflow[:MaxActiveMorphTargets]
		// Restore deterministic ascending target order for the kept top-K entries.
		slices.SortFunc(active, func(a, b activeMorphEntry) int {
			return cmp.Compare(a.index, b.index)
		})
	} else {
		active = all[:count]
	}

	var activeNorm, activeTan, activeUV bool
	for _, e := range active {
		if t.targetHasNormals[e.index] {
			activeNorm = true
		}
		if t.targetHasTangents[e.index] {
			activeTan = true
		}
		if t.targetHasTexCoords[e.index] {
			activeUV = true
		}
	}
	flags := t.strideTexels & 7
	if activeNorm && t.normOffset != 0 {
		flags |= (t.normOffset & 3) << 3
	}
	if activeTan && t.tanOffset != 0 {
		flags |= (t.tanOffset & 3) << 5
	}
	if activeUV && t.uvOffset != 0 {
		flags |= (t.uvOffset & 3) << 7
	}

	clear(t.scratch[:])
	binary.LittleEndian.PutUint32(t.scratch[0:], t.vertexCount)
	binary.LittleEndian.PutUint32(t.scratch[4:], t.deltaTexW)
	binary.LittleEndian.PutUint32(t.scratch[8:], uint32(len(active)))
	binary.LittleEndian.PutUint32(t.scratch[12:], flags)

	const idxBase = 16
	const wBase = 16 + morphActiveVec4Count*16
	for i, e := range active {
		binary.LittleEndian.PutUint32(t.scratch[idxBase+i*4:], e.index)
		binary.LittleEndian.PutUint32(t.scratch[wBase+i*4:], math.Float32bits(e.weight))
	}
	t.activeCount = len(active)
}

func (t *GPUMorphTable) flushRetired() error {
	var err error
	for i := range t.retired {
		err = errors.Join(err, t.retired[i].close())
	}
	t.retired = t.retired[:0]
	return err
}

// BeginFrame resets the dynamic-offset uniform ring cursor for a new frame and
// releases any older ring buffers and bind groups retired during previous frames'
// mid-encoder growth. Call once per frame before recording draws.
func (t *GPUMorphTable) BeginFrame() {
	if t == nil || t.closed {
		return
	}
	_ = t.flushRetired()
	t.frameStart = true
	t.frameReset = true
}

// SetWeights updates the morph target weights and marks the table dirty when
// any weight changes. Passing fewer weights than TargetCount (including nil)
// zeroes trailing weights; passing more weights than targets, a non-finite
// weight, or calling on a nil/closed table returns an error without mutating state.
func (t *GPUMorphTable) SetWeights(weights []float32) error {
	if t == nil || t.closed {
		return fmt.Errorf("%w: nil or closed morph table", ErrInvalidMesh)
	}
	if len(weights) > t.targetCount {
		return fmt.Errorf("%w: %d weights for %d morph targets", ErrInvalidMesh, len(weights), t.targetCount)
	}
	for i, w := range weights {
		if !finite(w) {
			return fmt.Errorf("%w: morph weight %d is not finite", ErrInvalidMesh, i)
		}
	}
	changed := false
	for i := range t.weights {
		var next float32
		if i < len(weights) {
			next = weights[i]
		}
		if next != t.weights[i] {
			changed = true
			break
		}
	}
	if !changed {
		return nil
	}
	for i := range t.weights {
		if i < len(weights) {
			t.weights[i] = weights[i]
		} else {
			t.weights[i] = 0
		}
	}
	t.dirty = true
	return nil
}

// Update uploads pending morph weights into the next dynamic-offset ring slot on
// dev (only the compact [MorphUniformSize]-byte uniform slice; zero vertex-buffer
// uploads). Returns (true, nil) when an upload occurred and (false, nil) when
// weights were unchanged. If dev is lost, dirty remains true so the next Update
// after restore uploads the pending pose. Never calls dev.Submit.
func (t *GPUMorphTable) Update(dev *gpu.Device) (bool, error) {
	if t == nil || t.closed {
		return false, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: morph table is nil or closed"}
	}
	if t.ownerScope != nil && t.ownerScope.Disposed() {
		return false, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: morph table scope is disposed"}
	}
	if dev == nil {
		dev = t.dev
	}
	if dev == nil || dev.IsLost() {
		return false, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if !t.Valid() {
		return false, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: morph table resources are not valid"}
	}
	if !t.dirty {
		return false, nil
	}
	t.dev = dev
	t.encodeUniforms()

	switch {
	case t.frameReset:
		t.ringSlot = 0
		t.frameReset = false
	case t.slotWritten:
		nextSlot := uint64(t.ringSlot) + 1
		if nextSlot >= uint64(t.ringCap) {
			if !t.frameStart && t.ringCap >= unframedMaxMorphSlots {
				t.ringSlot = 0
			} else {
				newCap := uint64(t.ringCap) * 2
				if !t.frameStart && newCap > uint64(unframedMaxMorphSlots) {
					newCap = uint64(unframedMaxMorphSlots)
				}
				if err := t.allocRing(dev, newCap, t.scratch[:]); err != nil {
					return false, err
				}
				t.slotWritten = true
				t.dirty = false
				t.weightUploads++
				return true, nil
			}
		} else {
			t.ringSlot = uint32(nextSlot)
		}
	}

	dev.WriteBuffer(t.ringBuf, uint64(t.ringSlot)*t.ringStride, t.scratch[:])
	t.slotWritten = true
	t.dirty = false
	t.weightUploads++
	return true, nil
}

// Bind binds t's morph bind group at group with the current dynamic uniform offset.
// Binding reserves the active uniform slot for the current encoder so a later
// [GPUMorphTable.Update] in the same frame advances past it instead of clobbering it.
func (t *GPUMorphTable) Bind(pass *gpu.RenderPass, group uint32) {
	if pass == nil || !t.Valid() {
		return
	}
	if t.frameReset {
		t.frameReset = false
		t.slotWritten = true
	}
	pass.SetBindGroup(group, t.ringBG, t.DynamicOffset())
}

// Layout returns t's bind group layout (identical to [MorphBindGroupLayout]).
func (t *GPUMorphTable) Layout() *gpu.BindGroupLayout {
	if t == nil {
		return nil
	}
	return t.layout
}

// BindGroup returns t's current bind group. Pair with [GPUMorphTable.DynamicOffset].
func (t *GPUMorphTable) BindGroup() *gpu.BindGroup {
	if t == nil {
		return nil
	}
	return t.ringBG
}

// DynamicOffset returns the byte offset into the uniform ring buffer for the
// most recent weight upload.
func (t *GPUMorphTable) DynamicOffset() uint32 {
	if t == nil {
		return 0
	}
	return uint32(uint64(t.ringSlot) * t.ringStride)
}

// DeltaTexture returns the immutable 2D FormatRGBA32Float delta texture.
func (t *GPUMorphTable) DeltaTexture() *gpu.Texture {
	if t == nil {
		return nil
	}
	return t.deltaTex
}

// DeltaTextureSize returns the width and height in texels of the delta texture.
func (t *GPUMorphTable) DeltaTextureSize() (width, height uint32) {
	if t == nil {
		return 0, 0
	}
	return t.deltaTexW, t.deltaTexH
}

// VertexCount returns the base mesh vertex count packed into the delta table.
func (t *GPUMorphTable) VertexCount() uint32 {
	if t == nil {
		return 0
	}
	return t.vertexCount
}

// TargetCount returns the total number of morph targets packed into the table.
func (t *GPUMorphTable) TargetCount() int {
	if t == nil {
		return 0
	}
	return t.targetCount
}

// ActiveCount returns the number of active non-zero targets encoded in the latest
// uniform upload (at most [MaxActiveMorphTargets]).
func (t *GPUMorphTable) ActiveCount() int {
	if t == nil {
		return 0
	}
	return t.activeCount
}

// HasNormals reports whether the delta texture carries per-vertex normal deltas.
func (t *GPUMorphTable) HasNormals() bool { return t != nil && t.hasNormals }

// HasTangents reports whether the delta texture carries per-vertex tangent deltas.
func (t *GPUMorphTable) HasTangents() bool { return t != nil && t.hasTangents }

// HasTexCoords reports whether the delta texture carries per-vertex UV set 0 deltas, which `morph_uv` adds.
func (t *GPUMorphTable) HasTexCoords() bool { return t != nil && t.uvOffset != 0 }

// Weights copies t's current weights into dst[:0] and returns the slice.
func (t *GPUMorphTable) Weights(dst []float32) []float32 {
	if t == nil {
		return dst[:0]
	}
	return append(dst[:0], t.weights...)
}

// Dirty reports whether pending weight changes await [GPUMorphTable.Update].
func (t *GPUMorphTable) Dirty() bool { return t != nil && t.dirty }

// WeightUploadCount returns how many compact weight-uniform uploads [GPUMorphTable.Update]
// has performed since creation.
func (t *GPUMorphTable) WeightUploadCount() uint64 {
	if t == nil {
		return 0
	}
	return t.weightUploads
}

// ByteSize returns total GPU memory held by the delta texture and active uniform ring.
func (t *GPUMorphTable) ByteSize() uint64 {
	if t == nil || t.closed {
		return 0
	}
	total := uint64(t.deltaTexW) * uint64(t.deltaTexH) * 16
	if t.ringBuf != nil {
		total += t.ringBuf.Size()
	}
	return total
}

// Valid reports whether t's GPU resources are open and live.
func (t *GPUMorphTable) Valid() bool {
	if t == nil || t.closed {
		return false
	}
	return t.deltaTex != nil && t.deltaTex.Valid() &&
		t.layout != nil && t.layout.Valid() &&
		t.ringBuf != nil && t.ringBuf.Valid() &&
		t.ringBG != nil && t.ringBG.Valid()
}

// Close releases all GPU resources and untracks all [Resources] entries
// immediately. Safe to call more than once.
func (t *GPUMorphTable) Close() error {
	if t == nil || t.closed {
		return nil
	}
	t.closed = true
	var err error
	err = errors.Join(err, t.flushRetired())
	untrackGPUResource(t.ringTrackID)
	t.ringTrackID = 0
	if t.ringBG != nil {
		err = errors.Join(err, t.ringBG.Close())
		t.ringBG = nil
	}
	if t.ringBuf != nil {
		err = errors.Join(err, t.ringBuf.Close())
		t.ringBuf = nil
	}
	disposeScope(t.ringScope)
	t.ringScope = nil

	untrackGPUResource(t.deltaTrackID)
	t.deltaTrackID = 0
	if t.layout != nil {
		err = errors.Join(err, t.layout.Close())
		t.layout = nil
	}
	if t.deltaTex != nil {
		err = errors.Join(err, t.deltaTex.Close())
		t.deltaTex = nil
	}
	disposeScope(t.baseScope)
	t.baseScope = nil
	return err
}

// GPUMorphSkinGroup joins a [GPUSkinPalette] and a [GPUMorphTable] into one
// combined bind group matching [MorphSkinWGSL] / [MorphSkinBindGroupLayout],
// keeping combined morph+skinning within WebGPU and WebGL 2's 4-bind-group
// limit even in lit PBR passes.
type GPUMorphSkinGroup struct {
	ownerScope *core.Scope
	baseScope  *core.Scope
	dev        *gpu.Device
	label      string
	closed     bool

	skin  *GPUSkinPalette
	morph *GPUMorphTable

	layout         *gpu.BindGroupLayout
	bgScope        *core.Scope
	bg             *gpu.BindGroup
	syncedGen      uint64
	syncedSkinBuf  *gpu.Buffer
	syncedDeltaTex *gpu.Texture
	retired        []retiredMorphRing
}

// NewGPUMorphSkinGroup creates a combined morph+skin bind group referencing skin
// and morph (without taking ownership of them), scoped to cx.
func NewGPUMorphSkinGroup(cx *core.Scope, dev *gpu.Device, skin *GPUSkinPalette, morph *GPUMorphTable, label string) (*GPUMorphSkinGroup, error) {
	if err := checkMorphScopeAndDevice(cx, dev); err != nil {
		return nil, err
	}
	if skin == nil || !skin.Valid() {
		return nil, fmt.Errorf("%w: invalid skin palette", ErrInvalidSkin)
	}
	if morph == nil || !morph.Valid() {
		return nil, fmt.Errorf("%w: invalid morph table", ErrInvalidMesh)
	}
	if label == "" {
		label = "render3d.morph_skin"
	}
	g := &GPUMorphSkinGroup{
		ownerScope: cx,
		baseScope:  morphChildScope(cx),
		dev:        dev,
		label:      label,
		skin:       skin,
		morph:      morph,
	}
	ok := false
	defer func() {
		if !ok {
			_ = g.Close()
		}
	}()

	var err error
	g.layout, err = MorphSkinBindGroupLayout(g.baseScope, dev)
	if err != nil {
		return nil, err
	}
	if err := g.rebuildBindGroup(dev); err != nil {
		return nil, err
	}
	morphRegisterCleanup(cx, func() {
		_ = g.Close()
	})
	ok = true
	return g, nil
}

func (g *GPUMorphSkinGroup) needsSync() bool {
	if g.bg == nil || !g.bg.Valid() {
		return true
	}
	return g.syncedGen != g.morph.ringGen ||
		g.syncedSkinBuf != g.skin.Buffer() ||
		g.syncedDeltaTex != g.morph.deltaTex
}

func (g *GPUMorphSkinGroup) rebuildBindGroup(dev *gpu.Device) error {
	bgScope := morphChildScope(g.baseScope)
	var (
		bg  *gpu.BindGroup
		err error
	)
	skinBuf := g.skin.Buffer()
	deltaTex := g.morph.deltaTex
	morphRunInScope(bgScope, func() {
		bg, err = dev.CreateBindGroupDesc(bgScope, gpu.BindGroupDesc{
			Label:  g.label + ".bg",
			Layout: g.layout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: skinBuf, Size: SkinUniformSize},
				{Binding: 1, Buffer: g.morph.ringBuf, Size: MorphUniformSize},
				{Binding: 2, Texture: deltaTex},
			},
		})
	})
	if err != nil {
		disposeScope(bgScope)
		return err
	}
	if g.bg != nil {
		g.retired = append(g.retired, retiredMorphRing{scope: g.bgScope, bg: g.bg})
	}
	g.bgScope = bgScope
	g.bg = bg
	g.syncedGen = g.morph.ringGen
	g.syncedSkinBuf = skinBuf
	g.syncedDeltaTex = deltaTex
	return nil
}

// BeginFrame flushes bind groups retired during prior frames' morph ring growth.
// Does not call morph.BeginFrame so callers owning a shared morph table control
// its frame boundary explicitly (or call both).
func (g *GPUMorphSkinGroup) BeginFrame() {
	if g == nil || g.closed {
		return
	}
	for i := range g.retired {
		_ = g.retired[i].close()
	}
	g.retired = g.retired[:0]
}

// Sync ensures the combined bind group points at morph's active uniform ring
// buffer and skin's active palette buffer after any mid-encoder ring growth,
// retiring any replaced bind group until [GPUMorphSkinGroup.BeginFrame] or
// [GPUMorphSkinGroup.Close].
func (g *GPUMorphSkinGroup) Sync(dev *gpu.Device) error {
	if g == nil || g.closed {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: morph skin group is nil or closed"}
	}
	if g.ownerScope != nil && g.ownerScope.Disposed() {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: morph skin group scope is disposed"}
	}
	if dev == nil {
		dev = g.dev
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if !g.skin.Valid() || !g.morph.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: skin palette or morph table is not valid"}
	}
	g.dev = dev
	if !g.needsSync() {
		return nil
	}
	return g.rebuildBindGroup(dev)
}

// Bind binds the combined morph+skin group at group with morph's current dynamic
// offset. If morph's uniform ring grew since the last bind, Bind automatically
// syncs the combined bind group first, retiring the previous one until
// [GPUMorphSkinGroup.BeginFrame] or [GPUMorphSkinGroup.Close], and reserves the
// bound morph uniform slot for the current encoder.
func (g *GPUMorphSkinGroup) Bind(pass *gpu.RenderPass, group uint32) {
	if pass == nil || !g.Valid() {
		return
	}
	if g.needsSync() {
		if err := g.Sync(g.dev); err != nil {
			return
		}
	}
	if g.morph.frameReset {
		g.morph.frameReset = false
		g.morph.slotWritten = true
	}
	pass.SetBindGroup(group, g.bg, g.morph.DynamicOffset())
}

// Layout returns g's bind group layout (identical to [MorphSkinBindGroupLayout]).
func (g *GPUMorphSkinGroup) Layout() *gpu.BindGroupLayout {
	if g == nil {
		return nil
	}
	return g.layout
}

// BindGroup returns g's active combined bind group.
func (g *GPUMorphSkinGroup) BindGroup() *gpu.BindGroup {
	if g == nil {
		return nil
	}
	return g.bg
}

// DynamicOffset returns morph's current dynamic uniform offset.
func (g *GPUMorphSkinGroup) DynamicOffset() uint32 {
	if g == nil || g.morph == nil {
		return 0
	}
	return g.morph.DynamicOffset()
}

// Skin returns the referenced [GPUSkinPalette].
func (g *GPUMorphSkinGroup) Skin() *GPUSkinPalette {
	if g == nil {
		return nil
	}
	return g.skin
}

// Morph returns the referenced [GPUMorphTable].
func (g *GPUMorphSkinGroup) Morph() *GPUMorphTable {
	if g == nil {
		return nil
	}
	return g.morph
}

// Valid reports whether g and its referenced skin palette and morph table are live.
func (g *GPUMorphSkinGroup) Valid() bool {
	if g == nil || g.closed {
		return false
	}
	return g.layout != nil && g.layout.Valid() &&
		g.bg != nil && g.bg.Valid() &&
		g.skin != nil && g.skin.Valid() &&
		g.morph != nil && g.morph.Valid()
}

// Close releases g's own bind group layout and bind groups without closing skin
// or morph. Safe to call more than once.
func (g *GPUMorphSkinGroup) Close() error {
	if g == nil || g.closed {
		return nil
	}
	g.closed = true
	var err error
	for i := range g.retired {
		err = errors.Join(err, g.retired[i].close())
	}
	g.retired = g.retired[:0]
	if g.bg != nil {
		err = errors.Join(err, g.bg.Close())
		g.bg = nil
	}
	disposeScope(g.bgScope)
	g.bgScope = nil
	if g.layout != nil {
		err = errors.Join(err, g.layout.Close())
		g.layout = nil
	}
	disposeScope(g.baseScope)
	g.baseScope = nil
	return err
}

// InstancedMorphOptions configures [NewInstancedMorphMesh] and
// [NewInstancedMorphMeshShared].
type InstancedMorphOptions struct {
	// Label names GPU resources in capture tools and [Resources] reports.
	Label string
	// InstanceCapacity is the initial per-frame instance capacity before ring
	// growth. Zero defaults to 16.
	InstanceCapacity int
	// Retained keeps CPU shadow copies of owned buffers and textures for
	// automatic device-loss recovery.
	Retained bool
}

type retiredInstMorphObj struct {
	scope   *core.Scope
	buf     *gpu.Buffer
	tex     *gpu.Texture
	bg      *gpu.BindGroup
	trackID uint64
}

func (r *retiredInstMorphObj) close() error {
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

// InstancedMorphMesh renders multiple instances of a morphed mesh in a single
// instanced draw call where each instance carries independent transform, color,
// custom data, and morph target weights indexed by @builtin(instance_index).
//
// Per-instance transforms live in a ring-suballocated [InstancedMeshLayout]
// vertex buffer, and per-instance morph weights live in a ring-suballocated 2D
// [gpu.FormatRGBA32Float] texture (4 weights packed per texel), paired with a
// dynamic-offset [InstancedMorphUniforms] ring buffer. Multiple Update+Draw
// batches inside the same command encoder never clobber one another. Call
// [InstancedMorphMesh.BeginFrame] once per frame to reset ring cursors and
// release retired growth allocations.
type InstancedMorphMesh struct {
	ownerScope *core.Scope
	baseScope  *core.Scope
	dev        *gpu.Device
	label      string
	retained   bool
	closed     bool

	baseMesh   *GPUMesh
	morphTable *GPUMorphTable
	ownsBase   bool
	ownsTable  bool

	layout *gpu.BindGroupLayout

	// Dynamic-offset uniform ring.
	uScope   *core.Scope
	uBuf     *gpu.Buffer
	uTrackID uint64
	uStride  uint64
	uCap     uint32
	uSlot    uint32
	uWritten bool

	// Per-instance vertex buffer ring (InstanceStride = 84 bytes per instance).
	vScope       *core.Scope
	vBuf         *gpu.Buffer
	vTrackID     uint64
	vCap         uint32 // in instances
	vCursor      uint32
	curVertOff   uint64
	vScratch     []byte
	instanceData []instMorphRecord

	// Per-instance weight 2D RGBA32Float texture ring.
	wScope         *core.Scope
	wTex           *gpu.Texture
	wTrackID       uint64
	texelsPerInst  uint32
	wInstsPerRow   uint32
	wTexW          uint32
	wTexH          uint32
	wRowCursor     uint32
	curBaseWTexel  uint32
	wScratch       []byte
	curActiveNorms bool
	curActiveTans  bool

	// Active bind group binding (uBuf, morphTable.deltaTex, wTex).
	bgScope *core.Scope
	bg      *gpu.BindGroup
	bgDirty bool

	frameStart    bool
	frameReset    bool
	dirty         bool
	instanceCount uint32
	uScratch      [InstancedMorphUniformSize]byte
	retired       []retiredInstMorphObj
}

type instMorphRecord struct {
	transform math3d.Mat4
	color     core.Color
	custom    math3d.Vec4
	weights   []float32
}

// NewInstancedMorphMesh uploads m's immutable base [GPUMesh] and [GPUMorphTable]
// and creates an [InstancedMorphMesh] scoped to cx.
func NewInstancedMorphMesh(cx *core.Scope, dev *gpu.Device, m MorphMesh, opts InstancedMorphOptions) (*InstancedMorphMesh, error) {
	if err := m.Validate(); err != nil {
		return nil, err
	}
	if err := checkMorphScopeAndDevice(cx, dev); err != nil {
		return nil, err
	}
	if !dev.SupportsFormat(gpu.FormatRGBA32Float) {
		return nil, gpu.Error{Code: gpu.ErrUnsupported, Message: "render3d: device does not support FormatRGBA32Float for instanced morph weights"}
	}
	label := opts.Label
	if label == "" {
		label = "render3d.instanced_morph"
	}
	baseScope := morphChildScope(cx)
	var (
		baseMesh *GPUMesh
		table    *GPUMorphTable
		err      error
	)
	morphRunInScope(baseScope, func() {
		baseMesh, err = UploadMesh(baseScope, dev, m.Base, MeshUpload{
			Label:    label + ".base",
			Retained: opts.Retained,
		})
	})
	if err != nil {
		disposeScope(baseScope)
		return nil, err
	}
	morphRunInScope(baseScope, func() {
		table, err = NewGPUMorphTable(baseScope, dev, m, MorphTableOptions{
			Label:    label + ".deltas",
			Retained: opts.Retained,
		})
	})
	if err != nil {
		_ = baseMesh.Close()
		disposeScope(baseScope)
		return nil, err
	}
	im, err := newInstancedMorphMesh(cx, baseScope, dev, baseMesh, table, true, true, opts)
	if err != nil {
		_ = table.Close()
		_ = baseMesh.Close()
		disposeScope(baseScope)
		return nil, err
	}
	return im, nil
}

// NewInstancedMorphMeshShared creates an [InstancedMorphMesh] sharing an existing
// immutable [GPUMesh] and [GPUMorphTable] without re-uploading base geometry or
// morph deltas. Closing the returned InstancedMorphMesh does not close base or
// table.
func NewInstancedMorphMeshShared(cx *core.Scope, dev *gpu.Device, base *GPUMesh, table *GPUMorphTable, opts InstancedMorphOptions) (*InstancedMorphMesh, error) {
	if err := checkMorphScopeAndDevice(cx, dev); err != nil {
		return nil, err
	}
	if base == nil || !base.Valid() {
		return nil, fmt.Errorf("%w: invalid base GPU mesh", ErrInvalidMesh)
	}
	if table == nil || !table.Valid() {
		return nil, fmt.Errorf("%w: invalid GPU morph table", ErrInvalidMesh)
	}
	if base.VertexCount() != table.VertexCount() {
		return nil, fmt.Errorf("%w: base mesh has %d vertices, morph table has %d", ErrInvalidMesh, base.VertexCount(), table.VertexCount())
	}
	if !dev.SupportsFormat(gpu.FormatRGBA32Float) {
		return nil, gpu.Error{Code: gpu.ErrUnsupported, Message: "render3d: device does not support FormatRGBA32Float for instanced morph weights"}
	}
	baseScope := morphChildScope(cx)
	im, err := newInstancedMorphMesh(cx, baseScope, dev, base, table, false, false, opts)
	if err != nil {
		disposeScope(baseScope)
		return nil, err
	}
	return im, nil
}

type stagedInstUniformRing struct {
	scope   *core.Scope
	buf     *gpu.Buffer
	trackID uint64
	cap     uint32
}

func (s *stagedInstUniformRing) close() error {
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

type stagedInstVertexRing struct {
	scope   *core.Scope
	buf     *gpu.Buffer
	trackID uint64
	cap     uint32
}

func (s *stagedInstVertexRing) close() error {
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

type stagedInstWeightTex struct {
	scope       *core.Scope
	tex         *gpu.Texture
	trackID     uint64
	instsPerRow uint32
	texW        uint32
	texH        uint32
}

func (s *stagedInstWeightTex) close() error {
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

type stagedInstBindGroup struct {
	scope *core.Scope
	bg    *gpu.BindGroup
}

func (s *stagedInstBindGroup) close() error {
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

func newInstancedMorphMesh(cx, baseScope *core.Scope, dev *gpu.Device, base *GPUMesh, table *GPUMorphTable, ownsBase, ownsTable bool, opts InstancedMorphOptions) (*InstancedMorphMesh, error) {
	if !dev.SupportsFormat(gpu.FormatRGBA32Float) {
		return nil, gpu.Error{Code: gpu.ErrUnsupported, Message: "render3d: device does not support FormatRGBA32Float for instanced morph weights"}
	}
	label := opts.Label
	if label == "" {
		label = "render3d.instanced_morph"
	}
	instCap := opts.InstanceCapacity
	if instCap <= 0 {
		instCap = defaultMorphInstCap
	}
	tCount := table.TargetCount()
	texelsPerInst := uint32((tCount + 3) / 4)
	if texelsPerInst == 0 {
		texelsPerInst = 1
	}
	maxDim := dev.Limits().MaxTextureDimension2D
	if maxDim == 0 {
		maxDim = defaultMorphTexMaxRow
	}
	if texelsPerInst > maxDim {
		return nil, fmt.Errorf("%w: %d morph targets require %d weight texels per instance, exceeding MaxTextureDimension2D %d", ErrInvalidMesh, tCount, texelsPerInst, maxDim)
	}

	m := &InstancedMorphMesh{
		ownerScope:    cx,
		baseScope:     baseScope,
		dev:           dev,
		label:         label,
		retained:      opts.Retained,
		baseMesh:      base,
		morphTable:    table,
		ownsBase:      ownsBase,
		ownsTable:     ownsTable,
		uStride:       alignedMorphUniformStride(dev, InstancedMorphUniformSize),
		texelsPerInst: texelsPerInst,
	}
	ok := false
	defer func() {
		if !ok {
			_ = m.Close()
		}
	}()

	var err error
	m.layout, err = InstancedMorphBindGroupLayout(m.baseScope, dev)
	if err != nil {
		return nil, err
	}

	initCap64 := uint64(instCap) * defaultMorphInstStride
	sv, err := m.stageVertexRing(dev, initCap64)
	if err != nil {
		return nil, err
	}
	m.commitVertexRing(sv)

	sw, err := m.stageWeightTexture(dev, initCap64, maxDim)
	if err != nil {
		return nil, err
	}
	m.commitWeightTexture(sw)

	m.encodeUniformsInto(m.uScratch[:], m.wTexW, 0, false, false)
	su, err := m.stageUniformRing(dev, uint64(defaultMorphRingSlots), m.uScratch[:])
	if err != nil {
		return nil, err
	}
	m.commitUniformRing(su)
	m.uWritten = true

	sbg, err := m.stageBindGroup(dev, m.uBuf, m.wTex)
	if err != nil {
		return nil, err
	}
	m.commitBindGroup(sbg)

	morphRegisterCleanup(cx, func() {
		_ = m.Close()
	})
	ok = true
	return m, nil
}

func (m *InstancedMorphMesh) stageUniformRing(dev *gpu.Device, slots uint64, initial []byte) (*stagedInstUniformRing, error) {
	if slots == 0 || slots > math.MaxUint32 || slots > math.MaxUint64/m.uStride {
		return nil, fmt.Errorf("%w: instanced morph uniform ring slot count %d overflows limits", ErrInvalidMesh, slots)
	}
	bufSize := m.uStride * slots
	if bufSize > math.MaxUint32 {
		return nil, fmt.Errorf("%w: instanced morph uniform ring size %d exceeds dynamic offset limit", ErrInvalidMesh, bufSize)
	}
	if lim := dev.Limits().MaxBufferSize; lim > 0 && bufSize > lim {
		return nil, fmt.Errorf("%w: instanced morph uniform ring size %d exceeds MaxBufferSize %d", ErrInvalidMesh, bufSize, lim)
	}
	scope := morphChildScope(m.baseScope)
	var data []byte
	if len(initial) > 0 {
		data = make([]byte, bufSize)
		copy(data, initial)
	}
	var (
		buf *gpu.Buffer
		err error
	)
	morphRunInScope(scope, func() {
		buf, err = dev.CreateBuffer(scope, gpu.BufferDesc{
			Label:    m.label + ".uniforms",
			Size:     bufSize,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Data:     data,
			Retained: m.retained,
		})
	})
	if err != nil {
		disposeScope(scope)
		return nil, err
	}
	trackID := morphTrackInScope(scope, GPUResource{
		Label: m.label + ".uniforms",
		Kind:  GPUResourceBuffer,
		Bytes: buf.Size(),
		Owner: "morph_gpu",
	})
	return &stagedInstUniformRing{scope: scope, buf: buf, trackID: trackID, cap: uint32(slots)}, nil
}

func (m *InstancedMorphMesh) commitUniformRing(s *stagedInstUniformRing) {
	if m.uBuf != nil {
		m.retired = append(m.retired, retiredInstMorphObj{scope: m.uScope, buf: m.uBuf, trackID: m.uTrackID})
	}
	m.uScope = s.scope
	m.uBuf = s.buf
	m.uTrackID = s.trackID
	m.uCap = s.cap
	m.uSlot = 0
	m.bgDirty = true
}

func (m *InstancedMorphMesh) stageVertexRing(dev *gpu.Device, instCap uint64) (*stagedInstVertexRing, error) {
	if instCap == 0 {
		instCap = 1
	}
	if instCap > math.MaxUint32 || instCap > math.MaxUint64/InstanceStride {
		return nil, fmt.Errorf("%w: instanced morph vertex capacity %d overflows buffer limits", ErrInvalidMesh, instCap)
	}
	bufSize := instCap * InstanceStride
	if lim := dev.Limits().MaxBufferSize; lim > 0 && bufSize > lim {
		return nil, fmt.Errorf("%w: instanced morph vertex ring size %d exceeds MaxBufferSize %d", ErrInvalidMesh, bufSize, lim)
	}
	scope := morphChildScope(m.baseScope)
	var (
		buf *gpu.Buffer
		err error
	)
	morphRunInScope(scope, func() {
		buf, err = dev.CreateBuffer(scope, gpu.BufferDesc{
			Label:    m.label + ".instances",
			Size:     bufSize,
			Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
			Retained: m.retained,
		})
	})
	if err != nil {
		disposeScope(scope)
		return nil, err
	}
	trackID := morphTrackInScope(scope, GPUResource{
		Label: m.label + ".instances",
		Kind:  GPUResourceBuffer,
		Bytes: buf.Size(),
		Owner: "morph_gpu",
	})
	return &stagedInstVertexRing{scope: scope, buf: buf, trackID: trackID, cap: uint32(instCap)}, nil
}

func (m *InstancedMorphMesh) commitVertexRing(s *stagedInstVertexRing) {
	if m.vBuf != nil {
		m.retired = append(m.retired, retiredInstMorphObj{scope: m.vScope, buf: m.vBuf, trackID: m.vTrackID})
	}
	m.vScope = s.scope
	m.vBuf = s.buf
	m.vTrackID = s.trackID
	m.vCap = s.cap
	m.vCursor = 0
}

func (m *InstancedMorphMesh) stageWeightTexture(dev *gpu.Device, minInstances uint64, maxDim uint32) (*stagedInstWeightTex, error) {
	if minInstances == 0 {
		minInstances = 1
	}
	instsPerRow := uint64(1)
	texW := uint64(m.texelsPerInst)
	texH := minInstances
	if texH > uint64(maxDim) {
		instsPerRow = uint64(maxDim) / uint64(m.texelsPerInst)
		if instsPerRow == 0 {
			instsPerRow = 1
		}
		texW = instsPerRow * uint64(m.texelsPerInst)
		texH = (minInstances + instsPerRow - 1) / instsPerRow
	}
	if texW > uint64(maxDim) || texH > uint64(maxDim) || texW*texH > math.MaxUint32 {
		return nil, fmt.Errorf("%w: instanced morph weights for %d instances exceed MaxTextureDimension2D %d", ErrInvalidMesh, minInstances, maxDim)
	}
	scope := morphChildScope(m.baseScope)
	var (
		tex *gpu.Texture
		err error
	)
	morphRunInScope(scope, func() {
		tex, err = dev.CreateTexture(scope, gpu.TextureDesc{
			Label:    m.label + ".inst_weights",
			Width:    uint32(texW),
			Height:   uint32(texH),
			Format:   gpu.FormatRGBA32Float,
			Usage:    gpu.TextureSampled | gpu.TextureCopyDst,
			Retained: m.retained,
		})
	})
	if err != nil {
		disposeScope(scope)
		return nil, err
	}
	trackID := morphTrackInScope(scope, GPUResource{
		Label:  m.label + ".inst_weights",
		Kind:   GPUResourceTexture,
		Bytes:  texW * texH * 16,
		Format: gpu.FormatRGBA32Float.String(),
		Owner:  "morph_gpu",
	})
	return &stagedInstWeightTex{
		scope:       scope,
		tex:         tex,
		trackID:     trackID,
		instsPerRow: uint32(instsPerRow),
		texW:        uint32(texW),
		texH:        uint32(texH),
	}, nil
}

func (m *InstancedMorphMesh) commitWeightTexture(s *stagedInstWeightTex) {
	if m.wTex != nil {
		m.retired = append(m.retired, retiredInstMorphObj{scope: m.wScope, tex: m.wTex, trackID: m.wTrackID})
	}
	m.wScope = s.scope
	m.wTex = s.tex
	m.wTrackID = s.trackID
	m.wInstsPerRow = s.instsPerRow
	m.wTexW = s.texW
	m.wTexH = s.texH
	m.wRowCursor = 0
	m.bgDirty = true
}

func (m *InstancedMorphMesh) stageBindGroup(dev *gpu.Device, uBuf *gpu.Buffer, wTex *gpu.Texture) (*stagedInstBindGroup, error) {
	scope := morphChildScope(m.baseScope)
	var (
		bg  *gpu.BindGroup
		err error
	)
	morphRunInScope(scope, func() {
		bg, err = dev.CreateBindGroupDesc(scope, gpu.BindGroupDesc{
			Label:  m.label + ".bg",
			Layout: m.layout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: uBuf, Size: InstancedMorphUniformSize},
				{Binding: 1, Texture: m.morphTable.deltaTex},
				{Binding: 2, Texture: wTex},
			},
		})
	})
	if err != nil {
		disposeScope(scope)
		return nil, err
	}
	return &stagedInstBindGroup{scope: scope, bg: bg}, nil
}

func (m *InstancedMorphMesh) commitBindGroup(s *stagedInstBindGroup) {
	if m.bg != nil {
		m.retired = append(m.retired, retiredInstMorphObj{scope: m.bgScope, bg: m.bg})
	}
	m.bgScope = s.scope
	m.bg = s.bg
	m.bgDirty = false
}

func (m *InstancedMorphMesh) encodeUniformsInto(dst []byte, wTexW, baseWTexel uint32, activeNorms, activeTans bool) {
	flags := m.morphTable.strideTexels & 7
	if activeNorms && m.morphTable.normOffset != 0 {
		flags |= (m.morphTable.normOffset & 3) << 3
	}
	if activeTans && m.morphTable.tanOffset != 0 {
		flags |= (m.morphTable.tanOffset & 3) << 5
	}
	// The shader skips targets at weight 0 itself, so UV deltas are on whenever a target has them.
	if m.morphTable.uvOffset != 0 {
		flags |= (m.morphTable.uvOffset & 3) << 7
	}
	binary.LittleEndian.PutUint32(dst[0:], m.morphTable.vertexCount)
	binary.LittleEndian.PutUint32(dst[4:], m.morphTable.deltaTexW)
	binary.LittleEndian.PutUint32(dst[8:], uint32(m.morphTable.targetCount))
	binary.LittleEndian.PutUint32(dst[12:], flags)

	binary.LittleEndian.PutUint32(dst[16:], wTexW)
	binary.LittleEndian.PutUint32(dst[20:], m.texelsPerInst)
	binary.LittleEndian.PutUint32(dst[24:], baseWTexel)
	binary.LittleEndian.PutUint32(dst[28:], 0)
}

func (m *InstancedMorphMesh) flushRetired() error {
	var err error
	for i := range m.retired {
		err = errors.Join(err, m.retired[i].close())
	}
	m.retired = m.retired[:0]
	return err
}

// BeginFrame resets ring cursors for the new frame and disposes/untracks GPU
// objects retired during previous frames' growth.
func (m *InstancedMorphMesh) BeginFrame() {
	if m == nil || m.closed {
		return
	}
	_ = m.flushRetired()
	if m.ownsTable && m.morphTable != nil {
		m.morphTable.BeginFrame()
	}
	m.frameStart = true
	m.frameReset = true
}

// SetInstances validates and stores per-instance transforms, optional colors,
// optional custom vec4 values, and optional per-instance morph target weight
// slices. Passing nil/empty colors uses opaque white; nil/empty custom uses zero;
// nil/empty perInstanceWeights zeroes all targets; shorter inner weight slices
// zero trailing targets. Non-finite transforms or weights, mismatched counts, or
// oversized weight slices return an error without mutating state.
func (m *InstancedMorphMesh) SetInstances(transforms []math3d.Mat4, colors []core.Color, custom []math3d.Vec4, perInstanceWeights [][]float32) error {
	if m == nil || m.closed {
		return fmt.Errorf("%w: nil or closed instanced morph mesh", ErrInvalidMesh)
	}
	n := len(transforms)
	if len(colors) != 0 && len(colors) != n {
		return fmt.Errorf("%w: %d colors for %d instances", ErrInvalidMesh, len(colors), n)
	}
	if len(custom) != 0 && len(custom) != n {
		return fmt.Errorf("%w: %d custom values for %d instances", ErrInvalidMesh, len(custom), n)
	}
	if len(perInstanceWeights) != 0 && len(perInstanceWeights) != n {
		return fmt.Errorf("%w: %d weight slices for %d instances", ErrInvalidMesh, len(perInstanceWeights), n)
	}
	tCount := m.morphTable.targetCount
	for i, mat := range transforms {
		for k, f := range mat {
			if !finite(f) {
				return fmt.Errorf("%w: instance %d transform[%d] is not finite", ErrInvalidMesh, i, k)
			}
		}
	}
	for i, c := range custom {
		if !finite(c.X) || !finite(c.Y) || !finite(c.Z) || !finite(c.W) {
			return fmt.Errorf("%w: instance %d custom value is not finite", ErrInvalidMesh, i)
		}
	}
	for i, ws := range perInstanceWeights {
		if len(ws) > tCount {
			return fmt.Errorf("%w: instance %d has %d weights for %d morph targets", ErrInvalidMesh, i, len(ws), tCount)
		}
		for ti, w := range ws {
			if !finite(w) {
				return fmt.Errorf("%w: instance %d morph weight %d is not finite", ErrInvalidMesh, i, ti)
			}
		}
	}

	if cap(m.instanceData) < n {
		m.instanceData = make([]instMorphRecord, n)
	} else {
		m.instanceData = m.instanceData[:n]
	}
	for i := range n {
		rec := &m.instanceData[i]
		rec.transform = transforms[i]
		if len(colors) == n {
			rec.color = colors[i]
		} else {
			rec.color = core.Color(0xffffffff)
		}
		if len(custom) == n {
			rec.custom = custom[i]
		} else {
			rec.custom = math3d.Vec4{}
		}
		if cap(rec.weights) < tCount {
			rec.weights = make([]float32, tCount)
		} else {
			rec.weights = rec.weights[:tCount]
			clear(rec.weights)
		}
		if len(perInstanceWeights) == n {
			copy(rec.weights, perInstanceWeights[i])
		}
	}
	m.dirty = true
	return nil
}

// SetInstanceWeight sets one target weight on one instance (matching Three.js
// InstancedMesh.setMorphAt) and marks the batch dirty when the value changes.
func (m *InstancedMorphMesh) SetInstanceWeight(instanceIndex, targetIndex int, weight float32) error {
	if m == nil || m.closed {
		return fmt.Errorf("%w: nil or closed instanced morph mesh", ErrInvalidMesh)
	}
	if instanceIndex < 0 || instanceIndex >= len(m.instanceData) {
		return fmt.Errorf("%w: instance index %d out of range [0, %d)", ErrInvalidMesh, instanceIndex, len(m.instanceData))
	}
	if targetIndex < 0 || targetIndex >= m.morphTable.targetCount {
		return fmt.Errorf("%w: morph target index %d out of range [0, %d)", ErrInvalidMesh, targetIndex, m.morphTable.targetCount)
	}
	if !finite(weight) {
		return fmt.Errorf("%w: morph weight is not finite", ErrInvalidMesh)
	}
	if m.instanceData[instanceIndex].weights[targetIndex] == weight {
		return nil
	}
	m.instanceData[instanceIndex].weights[targetIndex] = weight
	m.dirty = true
	return nil
}

// SetInstanceWeights replaces the morph weights of instanceIndex, zeroing any
// trailing targets when len(weights) < TargetCount.
func (m *InstancedMorphMesh) SetInstanceWeights(instanceIndex int, weights []float32) error {
	if m == nil || m.closed {
		return fmt.Errorf("%w: nil or closed instanced morph mesh", ErrInvalidMesh)
	}
	if instanceIndex < 0 || instanceIndex >= len(m.instanceData) {
		return fmt.Errorf("%w: instance index %d out of range [0, %d)", ErrInvalidMesh, instanceIndex, len(m.instanceData))
	}
	tCount := m.morphTable.targetCount
	if len(weights) > tCount {
		return fmt.Errorf("%w: %d weights for %d morph targets", ErrInvalidMesh, len(weights), tCount)
	}
	for i, w := range weights {
		if !finite(w) {
			return fmt.Errorf("%w: morph weight %d is not finite", ErrInvalidMesh, i)
		}
	}
	dst := m.instanceData[instanceIndex].weights
	changed := false
	for i := range dst {
		var next float32
		if i < len(weights) {
			next = weights[i]
		}
		if dst[i] != next {
			changed = true
			dst[i] = next
		}
	}
	if changed {
		m.dirty = true
	}
	return nil
}

// Update uploads pending per-instance transforms and per-instance morph weights
// into the next ring slices on dev (never touching the base vertex buffer).
// Multiple Update+Draw calls in one encoder stay completely isolated. Never
// calls dev.Submit.
func (m *InstancedMorphMesh) Update(dev *gpu.Device) (bool, error) {
	if m == nil || m.closed {
		return false, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: instanced morph mesh is nil or closed"}
	}
	if m.ownerScope != nil && m.ownerScope.Disposed() {
		return false, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: instanced morph mesh scope is disposed"}
	}
	if dev == nil {
		dev = m.dev
	}
	if dev == nil || dev.IsLost() {
		return false, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if !m.Valid() {
		return false, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: instanced morph mesh resources are not valid"}
	}
	if !m.dirty {
		return false, nil
	}
	m.dev = dev

	n := uint32(len(m.instanceData))
	if n == 0 {
		m.instanceCount = 0
		m.dirty = false
		return true, nil
	}

	// Stage all capacity checks and GPU allocations BEFORE mutating live cursors
	// or writing any buffers, so an allocation error leaves the previous batch intact.
	baseVStart := uint64(m.vCursor)
	baseRowStart := uint64(m.wRowCursor)
	baseUSlot := uint64(m.uSlot)
	baseUWritten := m.uWritten
	if m.frameReset {
		baseVStart = 0
		baseRowStart = 0
		baseUSlot = 0
		baseUWritten = false
	}

	var (
		stagedV  *stagedInstVertexRing
		stagedW  *stagedInstWeightTex
		stagedU  *stagedInstUniformRing
		stagedBG *stagedInstBindGroup
	)
	committed := false
	defer func() {
		if !committed {
			_ = stagedBG.close()
			_ = stagedU.close()
			_ = stagedW.close()
			_ = stagedV.close()
		}
	}()

	// 1. Plan/stage instance vertex ring.
	vStart := baseVStart
	if vStart+uint64(n) > uint64(m.vCap) {
		if !m.frameStart && uint64(m.vCap) >= uint64(n)*defaultMorphInstStride {
			vStart = 0
		} else {
			newCap := max(uint64(m.vCap)*2, vStart+uint64(n))
			sv, err := m.stageVertexRing(dev, newCap)
			if err != nil {
				return false, err
			}
			stagedV = sv
			vStart = 0
		}
	}

	// 2. Plan/stage per-instance weight 2D texture ring.
	maxDim := dev.Limits().MaxTextureDimension2D
	if maxDim == 0 {
		maxDim = defaultMorphTexMaxRow
	}
	wInstsPerRow := uint64(m.wInstsPerRow)
	wTexW := m.wTexW
	wTexH := uint64(m.wTexH)
	rowStart := baseRowStart
	rowsNeeded := (uint64(n) + wInstsPerRow - 1) / wInstsPerRow
	if rowStart+rowsNeeded > wTexH {
		if !m.frameStart && wTexH >= rowsNeeded*defaultMorphInstStride {
			rowStart = 0
		} else {
			minInsts := max(wTexH*wInstsPerRow*2, (rowStart+rowsNeeded)*wInstsPerRow)
			sw, err := m.stageWeightTexture(dev, minInsts, maxDim)
			if err != nil {
				return false, err
			}
			stagedW = sw
			wInstsPerRow = uint64(sw.instsPerRow)
			wTexW = sw.texW
			rowStart = 0
			rowsNeeded = (uint64(n) + wInstsPerRow - 1) / wInstsPerRow
		}
	}
	baseWTexel64 := rowStart * uint64(wTexW)
	if baseWTexel64 > math.MaxUint32 {
		return false, fmt.Errorf("%w: instanced morph weight base texel %d overflows uint32", ErrInvalidMesh, baseWTexel64)
	}
	baseWTexel := uint32(baseWTexel64)

	// Scan active normals/tangents so the uniform block can be staged before committing.
	activeNorms := false
	activeTans := false
	for i := range m.instanceData {
		for ti, w := range m.instanceData[i].weights {
			if w == 0 {
				continue
			}
			if m.morphTable.targetHasNormals[ti] {
				activeNorms = true
			}
			if m.morphTable.targetHasTangents[ti] {
				activeTans = true
			}
		}
	}
	var nextUniform [InstancedMorphUniformSize]byte
	m.encodeUniformsInto(nextUniform[:], wTexW, baseWTexel, activeNorms, activeTans)

	// 3. Plan/stage dynamic uniform ring.
	uSlot := baseUSlot
	if baseUWritten {
		nextSlot := uSlot + 1
		if nextSlot >= uint64(m.uCap) {
			if !m.frameStart && m.uCap >= unframedMaxMorphSlots {
				uSlot = 0
			} else {
				newCap := uint64(m.uCap) * 2
				if !m.frameStart && newCap > uint64(unframedMaxMorphSlots) {
					newCap = uint64(unframedMaxMorphSlots)
				}
				su, err := m.stageUniformRing(dev, newCap, nextUniform[:])
				if err != nil {
					return false, err
				}
				stagedU = su
				uSlot = 0
			}
		} else {
			uSlot = nextSlot
		}
	}

	// 4. Stage bind group if any referenced buffer/texture changed or bg is invalid.
	targetUBuf := m.uBuf
	if stagedU != nil {
		targetUBuf = stagedU.buf
	}
	targetWTex := m.wTex
	if stagedW != nil {
		targetWTex = stagedW.tex
	}
	if m.bgDirty || stagedU != nil || stagedW != nil || m.bg == nil || !m.bg.Valid() {
		sbg, err := m.stageBindGroup(dev, targetUBuf, targetWTex)
		if err != nil {
			return false, err
		}
		stagedBG = sbg
	}

	// All allocations succeeded: commit staged objects and perform GPU writes.
	committed = true
	if stagedV != nil {
		m.commitVertexRing(stagedV)
	}
	if stagedW != nil {
		m.commitWeightTexture(stagedW)
	}
	if stagedU != nil {
		m.commitUniformRing(stagedU)
	}
	if stagedBG != nil {
		m.commitBindGroup(stagedBG)
	}

	needBytes := int(n) * InstanceStride
	if cap(m.vScratch) < needBytes {
		m.vScratch = make([]byte, needBytes)
	} else {
		m.vScratch = m.vScratch[:needBytes]
	}
	for i := range m.instanceData {
		rec := &m.instanceData[i]
		out := m.vScratch[i*InstanceStride : (i+1)*InstanceStride]
		putMat4(out[InstanceModelOffset:], &rec.transform)
		c := uint32(rec.color)
		out[InstanceColorOffset+0] = byte(c >> 24)
		out[InstanceColorOffset+1] = byte(c >> 16)
		out[InstanceColorOffset+2] = byte(c >> 8)
		out[InstanceColorOffset+3] = byte(c)
		putF32(out[InstanceCustomOffset+0:], rec.custom.X)
		putF32(out[InstanceCustomOffset+4:], rec.custom.Y)
		putF32(out[InstanceCustomOffset+8:], rec.custom.Z)
		putF32(out[InstanceCustomOffset+12:], rec.custom.W)
	}
	vOff := vStart * InstanceStride
	dev.WriteBuffer(m.vBuf, vOff, m.vScratch)
	m.curVertOff = vOff
	m.vCursor = uint32(vStart) + n

	rowBytes := int(m.wTexW) * 16
	totalWBytes := int(rowsNeeded) * rowBytes
	if cap(m.wScratch) < totalWBytes {
		m.wScratch = make([]byte, totalWBytes)
	} else {
		m.wScratch = m.wScratch[:totalWBytes]
		clear(m.wScratch)
	}
	for i := range m.instanceData {
		ws := m.instanceData[i].weights
		baseTexel := uint32(i) * m.texelsPerInst
		for ti, w := range ws {
			if w == 0 {
				continue
			}
			texel := baseTexel + uint32(ti>>2)
			lane := uint32(ti & 3)
			off := int(texel)*16 + int(lane)*4
			binary.LittleEndian.PutUint32(m.wScratch[off:], math.Float32bits(w))
		}
	}
	// WriteTexture takes its bytes over, and the next call refills wScratch, so the upload gets its own copy.
	dev.WriteTexture(m.wTex, gpu.TextureCopy{
		Texture: m.wTex,
		OriginY: uint32(rowStart),
	}, slices.Clone(m.wScratch), gpu.DataLayout{
		BytesPerRow:  m.wTexW * 16,
		RowsPerImage: uint32(rowsNeeded),
	})
	m.curBaseWTexel = baseWTexel
	m.wRowCursor = uint32(rowStart + rowsNeeded)
	m.curActiveNorms = activeNorms
	m.curActiveTans = activeTans

	m.uScratch = nextUniform
	m.uSlot = uint32(uSlot)
	if stagedU == nil {
		dev.WriteBuffer(m.uBuf, uSlot*m.uStride, m.uScratch[:])
	}
	m.uWritten = true
	m.frameReset = false
	m.instanceCount = n
	m.dirty = false
	return true, nil
}

// Bind binds the instanced morph bind group at group with the current dynamic
// uniform offset, reserving the active uniform, vertex, and weight ring slices
// for the current encoder so a later [InstancedMorphMesh.Update] in the same
// frame never clobbers earlier draws.
func (m *InstancedMorphMesh) Bind(pass *gpu.RenderPass, group uint32) {
	if pass == nil || !m.Valid() {
		return
	}
	if m.frameReset {
		m.frameReset = false
		m.uWritten = true
	}
	pass.SetBindGroup(group, m.bg, m.DynamicOffset())
}

// Draw binds the instanced morph group at group, binds the immutable base mesh
// at vertex slot 0 and the per-instance transform buffer at vertex slot 1, and
// issues ONE instanced draw call for all active instances.
func (m *InstancedMorphMesh) Draw(pass *gpu.RenderPass, group uint32) {
	if pass == nil || !m.Valid() || m.instanceCount == 0 {
		return
	}
	m.Bind(pass, group)
	m.baseMesh.Bind(pass)
	pass.SetVertexBuffer(1, m.vBuf, m.curVertOff)
	if m.baseMesh.Indexed() {
		pass.DrawIndexedInstanced(m.baseMesh.IndexCount(), m.instanceCount, 0, 0, 0)
		return
	}
	pass.DrawInstanced(m.baseMesh.VertexCount(), m.instanceCount, 0, 0)
}

// Layout returns m's bind group layout (identical to [InstancedMorphBindGroupLayout]).
func (m *InstancedMorphMesh) Layout() *gpu.BindGroupLayout {
	if m == nil {
		return nil
	}
	return m.layout
}

// BindGroup returns m's current bind group.
func (m *InstancedMorphMesh) BindGroup() *gpu.BindGroup {
	if m == nil {
		return nil
	}
	return m.bg
}

// DynamicOffset returns the byte offset of the current uniform ring slot.
func (m *InstancedMorphMesh) DynamicOffset() uint32 {
	if m == nil {
		return 0
	}
	return uint32(uint64(m.uSlot) * m.uStride)
}

// InstanceCount returns the number of active instances uploaded by the last Update.
func (m *InstancedMorphMesh) InstanceCount() uint32 {
	if m == nil {
		return 0
	}
	return m.instanceCount
}

// TargetCount returns the morph target count of the underlying morph table.
func (m *InstancedMorphMesh) TargetCount() int {
	if m == nil || m.morphTable == nil {
		return 0
	}
	return m.morphTable.TargetCount()
}

// Mesh returns the immutable base [GPUMesh].
func (m *InstancedMorphMesh) Mesh() *GPUMesh {
	if m == nil {
		return nil
	}
	return m.baseMesh
}

// MorphTable returns the underlying immutable [GPUMorphTable].
func (m *InstancedMorphMesh) MorphTable() *GPUMorphTable {
	if m == nil {
		return nil
	}
	return m.morphTable
}

// ByteSize returns total GPU memory owned by m (including base mesh and morph
// table when created by [NewInstancedMorphMesh]).
func (m *InstancedMorphMesh) ByteSize() uint64 {
	if m == nil || m.closed {
		return 0
	}
	var total uint64
	if m.ownsBase && m.baseMesh != nil {
		total += m.baseMesh.ByteSize()
	}
	if m.ownsTable && m.morphTable != nil {
		total += m.morphTable.ByteSize()
	}
	if m.uBuf != nil {
		total += m.uBuf.Size()
	}
	if m.vBuf != nil {
		total += m.vBuf.Size()
	}
	total += uint64(m.wTexW) * uint64(m.wTexH) * 16
	return total
}

// Valid reports whether m and its underlying base mesh and morph table are live.
func (m *InstancedMorphMesh) Valid() bool {
	if m == nil || m.closed {
		return false
	}
	return m.baseMesh != nil && m.baseMesh.Valid() &&
		m.morphTable != nil && m.morphTable.Valid() &&
		m.layout != nil && m.layout.Valid() &&
		m.uBuf != nil && m.uBuf.Valid() &&
		m.vBuf != nil && m.vBuf.Valid() &&
		m.wTex != nil && m.wTex.Valid() &&
		m.bg != nil && m.bg.Valid()
}

// Close releases all GPU resources owned by m and untracks all [Resources]
// entries. Safe to call more than once.
func (m *InstancedMorphMesh) Close() error {
	if m == nil || m.closed {
		return nil
	}
	m.closed = true
	m.instanceCount = 0
	var err error
	err = errors.Join(err, m.flushRetired())
	if m.bg != nil {
		err = errors.Join(err, m.bg.Close())
		m.bg = nil
	}
	disposeScope(m.bgScope)
	m.bgScope = nil

	untrackGPUResource(m.uTrackID)
	m.uTrackID = 0
	if m.uBuf != nil {
		err = errors.Join(err, m.uBuf.Close())
		m.uBuf = nil
	}
	disposeScope(m.uScope)
	m.uScope = nil

	untrackGPUResource(m.vTrackID)
	m.vTrackID = 0
	if m.vBuf != nil {
		err = errors.Join(err, m.vBuf.Close())
		m.vBuf = nil
	}
	disposeScope(m.vScope)
	m.vScope = nil

	untrackGPUResource(m.wTrackID)
	m.wTrackID = 0
	if m.wTex != nil {
		err = errors.Join(err, m.wTex.Close())
		m.wTex = nil
	}
	disposeScope(m.wScope)
	m.wScope = nil

	if m.layout != nil {
		err = errors.Join(err, m.layout.Close())
		m.layout = nil
	}
	if m.ownsTable && m.morphTable != nil {
		err = errors.Join(err, m.morphTable.Close())
		m.morphTable = nil
	}
	if m.ownsBase && m.baseMesh != nil {
		err = errors.Join(err, m.baseMesh.Close())
		m.baseMesh = nil
	}
	disposeScope(m.baseScope)
	m.baseScope = nil
	return err
}

// MorphPipelineOptions configures GPU morph render pipelines.
type MorphPipelineOptions struct {
	Label        string
	ColorFormat  gpu.TextureFormat
	DepthFormat  gpu.TextureFormat
	DoubleSided  bool
	SampleCount  int
	LinearOutput bool
	ReversedZ    bool
	Retained     bool
}

// MorphShadowPipelineOptions configures depth-only GPU morph shadow pipelines.
type MorphShadowPipelineOptions struct {
	Label               string
	DepthFormat         gpu.TextureFormat
	CullMode            gpu.CullMode
	FrontFace           gpu.FrontFace
	DepthBias           int32
	DepthBiasSlopeScale float32
	Retained            bool
}

func buildMorphColorPipeline(cx *core.Scope, dev *gpu.Device, src, defaultLabel string, layouts []*gpu.BindGroupLayout, vbufs []gpu.VertexBufferLayout, opts MorphPipelineOptions) (*gpu.Pipeline, error) {
	if err := checkMorphScopeAndDevice(cx, dev); err != nil {
		return nil, err
	}
	for i, l := range layouts {
		if l == nil || !l.Valid() {
			return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: fmt.Sprintf("render3d: invalid bind group layout at index %d", i)}
		}
	}
	mod, err := compileCachedWGSL(src)
	if err != nil {
		return nil, fmt.Errorf("render3d: compile %s shader: %w", defaultLabel, err)
	}
	colorFormat := opts.ColorFormat
	if colorFormat == gpu.FormatUndefined {
		colorFormat = dev.SurfaceFormat()
	}
	cull := gpu.CullBack
	if opts.DoubleSided {
		cull = gpu.CullNone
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
			FrontFace: gpu.FrontCCW,
			CullMode:  cull,
		},
		Targets:      []gpu.ColorTargetState{{Format: colorFormat, WriteMask: gpu.ColorWriteAll}},
		DepthStencil: DepthStencilState(opts.DepthFormat, true, opts.ReversedZ),
		SampleCount:  samples,
		Retained:     opts.Retained,
	}
	var pipe *gpu.Pipeline
	morphRunInScope(cx, func() {
		pipe, err = dev.CreatePipeline(cx, desc)
	})
	return pipe, err
}

func buildMorphShadowPipeline(cx *core.Scope, dev *gpu.Device, src, defaultLabel string, casterLayout, morphLayout *gpu.BindGroupLayout, vbufs []gpu.VertexBufferLayout, opts MorphShadowPipelineOptions) (*gpu.Pipeline, error) {
	if err := checkMorphScopeAndDevice(cx, dev); err != nil {
		return nil, err
	}
	if casterLayout == nil || !casterLayout.Valid() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid shadow caster bind group layout"}
	}
	if morphLayout == nil || !morphLayout.Valid() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid morph bind group layout"}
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
	morphRunInScope(cx, func() {
		pipe, err = dev.CreatePipeline(cx, gpu.PipelineDesc{
			Label:         label,
			Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_shadow"},
			Layouts:       []*gpu.BindGroupLayout{casterLayout, morphLayout},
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

// NewGPUMorphMeshPipeline compiles [GPUMorphMeshWGSL] for rigid GPU-morphed
// meshes using [MeshVertexLayout], camLayout at [CameraGroup] (0), and
// morphLayout at [MorphGroup] (1).
func NewGPUMorphMeshPipeline(cx *core.Scope, dev *gpu.Device, camLayout, morphLayout *gpu.BindGroupLayout, opts MorphPipelineOptions) (*gpu.Pipeline, error) {
	return buildMorphColorPipeline(cx, dev, GPUMorphMeshWGSL, "render3d.gpu_morph_mesh",
		[]*gpu.BindGroupLayout{camLayout, morphLayout},
		[]gpu.VertexBufferLayout{MeshVertexLayout()}, opts)
}

// NewLitPBRMorphPipeline compiles [LitPBRMorphWGSL] (or its linear variant when
// opts.LinearOutput is set) using [MeshVertexLayout], camLayout at [CameraGroup],
// lightLayout at [LightGroup], drawLayout at [PBRDrawGroup], and morphLayout at
// [LitPBRMorphGroup].
func NewLitPBRMorphPipeline(cx *core.Scope, dev *gpu.Device, camLayout, lightLayout, drawLayout, morphLayout *gpu.BindGroupLayout, opts MorphPipelineOptions) (*gpu.Pipeline, error) {
	src := LitPBRMorphWGSL
	if opts.LinearOutput {
		src = litPBRMorphLinearWGSL
	}
	return buildMorphColorPipeline(cx, dev, src, "render3d.lit_pbr_morph",
		[]*gpu.BindGroupLayout{camLayout, lightLayout, drawLayout, morphLayout},
		[]gpu.VertexBufferLayout{MeshVertexLayout()}, opts)
}

// NewGPUMorphSkinnedPipeline compiles [GPUMorphSkinnedWGSL] for combined GPU
// morph + skinning using [SkinnedVertexLayout], camLayout at [CameraGroup] (0),
// and morphSkinLayout at [MorphGroup] (1).
func NewGPUMorphSkinnedPipeline(cx *core.Scope, dev *gpu.Device, camLayout, morphSkinLayout *gpu.BindGroupLayout, opts MorphPipelineOptions) (*gpu.Pipeline, error) {
	return buildMorphColorPipeline(cx, dev, GPUMorphSkinnedWGSL, "render3d.gpu_morph_skinned",
		[]*gpu.BindGroupLayout{camLayout, morphSkinLayout},
		[]gpu.VertexBufferLayout{SkinnedVertexLayout()}, opts)
}

// NewLitPBRMorphSkinnedPipeline compiles [LitPBRMorphSkinnedWGSL] (or its linear
// variant when opts.LinearOutput is set) for combined GPU morph + skinning with
// PBR lighting at [LitPBRMorphGroup] (3).
func NewLitPBRMorphSkinnedPipeline(cx *core.Scope, dev *gpu.Device, camLayout, lightLayout, drawLayout, morphSkinLayout *gpu.BindGroupLayout, opts MorphPipelineOptions) (*gpu.Pipeline, error) {
	src := LitPBRMorphSkinnedWGSL
	if opts.LinearOutput {
		src = litPBRMorphSkinnedLinearWGSL
	}
	return buildMorphColorPipeline(cx, dev, src, "render3d.lit_pbr_morph_skinned",
		[]*gpu.BindGroupLayout{camLayout, lightLayout, drawLayout, morphSkinLayout},
		[]gpu.VertexBufferLayout{SkinnedVertexLayout()}, opts)
}

// NewInstancedMorphMeshPipeline compiles [InstancedMorphMeshWGSL] for single-draw
// instanced morphed meshes using [MeshVertexLayout] (slot 0) and
// [InstancedMeshLayout] (slot 1), camLayout at [CameraGroup] (0), and
// instMorphLayout at [MorphGroup] (1).
func NewInstancedMorphMeshPipeline(cx *core.Scope, dev *gpu.Device, camLayout, instMorphLayout *gpu.BindGroupLayout, opts MorphPipelineOptions) (*gpu.Pipeline, error) {
	return buildMorphColorPipeline(cx, dev, InstancedMorphMeshWGSL, "render3d.instanced_morph_mesh",
		[]*gpu.BindGroupLayout{camLayout, instMorphLayout},
		[]gpu.VertexBufferLayout{MeshVertexLayout(), InstancedMeshLayout()}, opts)
}

// NewLitPBRInstancedMorphPipeline compiles [LitPBRInstancedMorphWGSL] (or its
// linear variant when opts.LinearOutput is set) for single-draw lit PBR
// instanced morphed meshes at [LitPBRMorphGroup] (3).
func NewLitPBRInstancedMorphPipeline(cx *core.Scope, dev *gpu.Device, camLayout, lightLayout, drawLayout, instMorphLayout *gpu.BindGroupLayout, opts MorphPipelineOptions) (*gpu.Pipeline, error) {
	src := LitPBRInstancedMorphWGSL
	if opts.LinearOutput {
		src = litPBRInstancedMorphLinearWGSL
	}
	return buildMorphColorPipeline(cx, dev, src, "render3d.lit_pbr_instanced_morph",
		[]*gpu.BindGroupLayout{camLayout, lightLayout, drawLayout, instMorphLayout},
		[]gpu.VertexBufferLayout{MeshVertexLayout(), InstancedMeshLayout()}, opts)
}

// NewMorphShadowPipeline compiles [MorphShadowDepthWGSL] for depth-only shadow
// passes of rigid GPU-morphed meshes. Pass [DirectionalShadowMap.CasterLayout]
// (or a matching light_mvp layout) as casterLayout and [GPUMorphTable.Layout]
// as morphLayout.
func NewMorphShadowPipeline(cx *core.Scope, dev *gpu.Device, casterLayout, morphLayout *gpu.BindGroupLayout, opts MorphShadowPipelineOptions) (*gpu.Pipeline, error) {
	return buildMorphShadowPipeline(cx, dev, MorphShadowDepthWGSL, "render3d.morph_shadow",
		casterLayout, morphLayout,
		[]gpu.VertexBufferLayout{{
			Stride:   MeshVertexStride,
			StepMode: gpu.StepVertex,
			Attributes: []gpu.VertexAttribute{{
				Format:   gpu.VertexFloat32x3,
				Offset:   MeshPositionOffset,
				Location: MeshPositionLocation,
			}},
		}}, opts)
}

// NewMorphSkinnedShadowPipeline compiles [MorphSkinnedShadowDepthWGSL] for
// depth-only shadow passes of combined GPU-morphed + skinned meshes (morph
// applied first, then skeletal skinning).
func NewMorphSkinnedShadowPipeline(cx *core.Scope, dev *gpu.Device, casterLayout, morphSkinLayout *gpu.BindGroupLayout, opts MorphShadowPipelineOptions) (*gpu.Pipeline, error) {
	return buildMorphShadowPipeline(cx, dev, MorphSkinnedShadowDepthWGSL, "render3d.morph_skinned_shadow",
		casterLayout, morphSkinLayout,
		[]gpu.VertexBufferLayout{{
			Stride:   SkinnedVertexStride,
			StepMode: gpu.StepVertex,
			Attributes: []gpu.VertexAttribute{
				{Format: gpu.VertexFloat32x3, Offset: SkinnedPositionOffset, Location: SkinnedPositionLocation},
				{Format: gpu.VertexUint32x4, Offset: SkinnedJointsOffset, Location: SkinnedJointsLocation},
				{Format: gpu.VertexFloat32x4, Offset: SkinnedWeightsOffset, Location: SkinnedWeightsLocation},
			},
		}}, opts)
}

// NewInstancedMorphShadowPipeline compiles [InstancedMorphShadowDepthWGSL] for
// depth-only shadow passes of [InstancedMorphMesh] batches in a single instanced
// draw call.
func NewInstancedMorphShadowPipeline(cx *core.Scope, dev *gpu.Device, casterLayout, instMorphLayout *gpu.BindGroupLayout, opts MorphShadowPipelineOptions) (*gpu.Pipeline, error) {
	return buildMorphShadowPipeline(cx, dev, InstancedMorphShadowDepthWGSL, "render3d.instanced_morph_shadow",
		casterLayout, instMorphLayout,
		[]gpu.VertexBufferLayout{
			{
				Stride:   MeshVertexStride,
				StepMode: gpu.StepVertex,
				Attributes: []gpu.VertexAttribute{{
					Format:   gpu.VertexFloat32x3,
					Offset:   MeshPositionOffset,
					Location: MeshPositionLocation,
				}},
			},
			{
				Stride:   InstanceStride,
				StepMode: gpu.StepInstance,
				Attributes: []gpu.VertexAttribute{
					{Format: gpu.VertexFloat32x4, Offset: InstanceModelOffset, Location: InstanceModelLocation},
					{Format: gpu.VertexFloat32x4, Offset: InstanceModelOffset + 16, Location: InstanceModelLocation + 1},
					{Format: gpu.VertexFloat32x4, Offset: InstanceModelOffset + 32, Location: InstanceModelLocation + 2},
					{Format: gpu.VertexFloat32x4, Offset: InstanceModelOffset + 48, Location: InstanceModelLocation + 3},
				},
			},
		}, opts)
}

// CasterLayout returns s's shadow-caster uniform bind group layout (@group(0)
// @binding(0) dynamic light_mvp), for creating custom or GPU-morphed shadow
// caster pipelines such as [NewMorphShadowPipeline] and
// [NewMorphSkinnedShadowPipeline].
func (s *DirectionalShadowMap) CasterLayout() *gpu.BindGroupLayout {
	if s == nil {
		return nil
	}
	return s.casterLayout
}

// DrawMorphCaster records one rigid GPU-morphed shadow caster inside an active
// [DirectionalShadowMap.BeginShadowPass] render pass using pipe (created via
// [NewMorphShadowPipeline]).
func (s *DirectionalShadowMap) DrawMorphCaster(pass *gpu.RenderPass, pipe *gpu.Pipeline, mesh *GPUMesh, morph *GPUMorphTable, model math3d.Mat4) bool {
	if s == nil || pass == nil || s.passDev == nil || !s.Valid() || pipe == nil || !pipe.Valid() || !mesh.Valid() || !morph.Valid() {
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
	morph.Bind(pass, MorphGroup)
	mesh.Draw(pass)
	return true
}

// DrawMorphSkinnedCaster records one combined GPU-morphed + skinned shadow
// caster inside an active [DirectionalShadowMap.BeginShadowPass] render pass
// using pipe (created via [NewMorphSkinnedShadowPipeline]).
func (s *DirectionalShadowMap) DrawMorphSkinnedCaster(pass *gpu.RenderPass, pipe *gpu.Pipeline, mesh *GPUSkinnedMesh, morphSkin *GPUMorphSkinGroup, model math3d.Mat4) bool {
	if s == nil || pass == nil || s.passDev == nil || !s.Valid() || pipe == nil || !pipe.Valid() || !mesh.Valid() || !morphSkin.Valid() {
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
	morphSkin.Bind(pass, MorphGroup)
	mesh.Draw(pass)
	return true
}

// DrawInstancedMorphCaster records an [InstancedMorphMesh] batch as shadow
// casters in one instanced draw call inside [DirectionalShadowMap.BeginShadowPass]
// using pipe (created via [NewInstancedMorphShadowPipeline]).
func (s *DirectionalShadowMap) DrawInstancedMorphCaster(pass *gpu.RenderPass, pipe *gpu.Pipeline, inst *InstancedMorphMesh, model math3d.Mat4) bool {
	if s == nil || pass == nil || s.passDev == nil || !s.Valid() || pipe == nil || !pipe.Valid() || !inst.Valid() || inst.InstanceCount() == 0 {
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
	inst.Draw(pass, MorphGroup)
	return true
}
