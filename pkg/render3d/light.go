package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	// LightGroup is the bind group index the 3D shaders in this repository reserve for scene lights:
	// [GPULightBuffer.BindGroup] goes in this slot of lit 3D pipelines' Layouts, and [LightWGSL] declares it there.
	LightGroup = 1

	// PBRDrawGroup is the bind group index [LitPBRWGSL] reserves for the per-draw transform and
	// [PBRMaterial] uniform block ([PBRDrawBuffer.BindGroup]).
	PBRDrawGroup = 2

	// MaxDirectionalLights is the maximum number of directional lights a [LightRig] encodes into the GPU uniform block.
	MaxDirectionalLights = 4

	// MaxPointLights is the maximum number of point lights a [LightRig] encodes into the GPU uniform block.
	MaxPointLights = 16

	// LightUniformSize is the byte size of the light uniform block that [LightRig.AppendUniformData] and [LightUniforms.Encode] write and [LightWGSL] declares: ambient (16) + counts (16) + MaxDirectionalLights*32 + MaxPointLights*32 + [MaxSpotLights]*48 + dir_masks (16) + point_masks (64) + spot_masks (32) + spot_cookie_vp ([MaxSpotLights]*64) + spot_cookie_uv ([MaxSpotLights]*16) + point_cookie_inv_rot (MaxPointLights*16) + point_cookie_uv (MaxPointLights*16) + hemisphere (48) + specular_cuts (112) = 2480 bytes.
	LightUniformSize = 16 + 16 + MaxDirectionalLights*32 + MaxPointLights*32 + MaxSpotLights*48 + 16 + 64 + 32 + MaxSpotLights*64 + MaxSpotLights*16 + MaxPointLights*16 + MaxPointLights*16 + 48 + 112

	// PBRDrawUniformSize is the byte size of the per-draw PBR uniform block that [PBRDrawUniform.Encode]
	// writes: model (64) + normal_matrix (64) + base_color (16) + pbr_params (16) + emissive (16) + visibility (16) + uv_transform (16) + ext_params (16) = 224 bytes.
	PBRDrawUniformSize = 64 + 64 + 16 + 16 + 16 + 16 + 16 + 16

	minPerceptualRoughness = 0.045
	dielectricF0           = 0.04
	minPointLightDistSq    = 1e-4
	minLightDirLenSq       = 1e-12
)

// LightWGSLForGroup returns [LightWGSL] with the light uniform and spot cookie atlas bindings placed at @group(group) instead of [LightGroup], for custom shaders whose group 1 already holds something else, such as a [CustomMaterial] with its ExtraLayout at group 3.
func LightWGSLForGroup(group uint32) string {
	return strings.ReplaceAll(LightWGSL, "@group(1)", fmt.Sprintf("@group(%d)", group))
}

// ErrInvalidLight is wrapped by every error light validation or upload returns for malformed light definitions.
var ErrInvalidLight = errors.New("render3d: invalid light")

// LightWGSL declares the scene lighting uniform block at @group(1) @binding(0) as the variable lights,
// along with portable glTF 2.0 metallic-roughness PBR shading helpers:
//
//   - point_light_attenuation(dist_sq, light_range) -> f32
//   - spot_cone_attenuation(spot_dir, l, angle_scale, angle_offset) -> f32
//   - pbr_brdf(n, v, l, base_color, metallic, roughness) -> vec3<f32>
//   - shade_pbr(world_pos, normal, view_dir, base_color, metallic, roughness) -> vec3<f32>
//   - shade_pbr_shadowed(world_pos, normal, view_dir, base_color, metallic, roughness, shadow_vis) -> vec3<f32>
//   - shade_pbr_visibility(world_pos, normal, view_dir, base_color, metallic, roughness, directional0_vis, point0_vis, spot0_vis) -> vec3<f32>
//   - linear_to_srgb_channel(c) -> f32
//   - linear_to_srgb(rgb) -> vec3<f32>
//   - visibility_dither_threshold(frag_xy) -> f32 and visibility_dither_discard(vis_dissolve, vis_y, frag_xy) -> bool ([VisibilityDitherWGSL])
//
// Prepend [CameraWGSL] and LightWGSL to any 3D shader that reads scene lights; the block's layout
// matches [LightUniforms.Encode] and [LightRig.AppendUniformData] byte for byte, and the shading math
// matches [EvaluatePBR], [ShadePoint], [ShadePointShadowed], [ShadePointVisibility], [PointLightAttenuation], [SpotConeAttenuation], and [LinearToSRGB].
const LightWGSL = lightBindingsWGSL + PBRReflectWGSL + lightShadingWGSL

const lightBindingsWGSL = `struct DirectionalLightUniform {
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
	hemi_sky: vec4<f32>,
	hemi_ground: vec4<f32>,
	hemi_up: vec4<f32>,
	specular_cuts: array<vec4<f32>, 7>,
}

@group(1) @binding(0) var<uniform> lights: LightRigUniform;
@group(1) @binding(1) var spot_cookie_atlas: texture_2d<f32>;
@group(1) @binding(2) var spot_cookie_sampler: sampler;

fn hemisphere_fill(n: vec3<f32>) -> vec3<f32> {
	if (lights.hemi_sky.w <= 0.0) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let up_len2 = dot(lights.hemi_up.xyz, lights.hemi_up.xyz);
	var up = vec3<f32>(0.0, 1.0, 0.0);
	if (up_len2 > 1e-12) {
		up = lights.hemi_up.xyz / sqrt(up_len2);
	}
	let t = clamp(0.5 * dot(n, up) + 0.5, 0.0, 1.0);
	return mix(lights.hemi_ground.xyz, lights.hemi_sky.xyz, t);
}

// light_specular_cut_at returns the share of its specular reflection that a light leaves out, by its slot: 4 directional, 16 point and 8 spot lights.
fn light_specular_cut_at(slot: u32) -> f32 {
	let v = lights.specular_cuts[slot / 4u];
	let lane = slot % 4u;
	if (lane == 0u) { return v.x; }
	if (lane == 1u) { return v.y; }
	if (lane == 2u) { return v.z; }
	return v.w;
}

fn light_mask_u32(v: vec4<u32>, lane: u32) -> u32 {
	if (lane == 0u) { return v.x; }
	if (lane == 1u) { return v.y; }
	if (lane == 2u) { return v.z; }
	return v.w;
}

fn spot_shadow_tile_for_slot(si: u32) -> i32 {
	let packed = lights.counts.w;
	if ((packed & 0x80000000u) == 0u) {
		if (si < 4u) {
			return i32(si);
		}
		return -1;
	}
	let code = (packed >> (si * 3u)) & 7u;
	if (code == 0u || code > 4u) {
		return -1;
	}
	return i32(code - 1u);
}

fn spot_vis_for_tile(spot_vis: vec4<f32>, tile: i32) -> f32 {
	if (tile == 0) { return spot_vis.x; }
	if (tile == 1) { return spot_vis.y; }
	if (tile == 2) { return spot_vis.z; }
	if (tile == 3) { return spot_vis.w; }
	return 1.0;
}

fn point_shadow_tile_for_slot(pi: u32) -> i32 {
	let p0 = bitcast<u32>(lights.hemi_ground.w);
	if ((p0 & 0x20000000u) == 0u) {
		if (pi < 4u) {
			return i32(pi);
		}
		return -1;
	}
	var packed = p0;
	var shift = pi * 3u;
	if (pi >= 8u) {
		packed = bitcast<u32>(lights.hemi_up.w);
		shift = (pi - 8u) * 3u;
	}
	let code = (packed >> shift) & 7u;
	if (code == 0u || code > 4u) {
		return -1;
	}
	return i32(code - 1u);
}

fn point_vis_for_tile(point_vis: vec4<f32>, tile: i32) -> f32 {
	if (tile == 0) { return point_vis.x; }
	if (tile == 1) { return point_vis.y; }
	if (tile == 2) { return point_vis.z; }
	if (tile == 3) { return point_vis.w; }
	return 1.0;
}

fn light_mask_matches(light_mask: u32, draw_layer: u32) -> bool {
	var eff_layer = draw_layer;
	if (eff_layer == 0u) {
		eff_layer = 1u;
	}
	if (light_mask == 0u) {
		return true;
	}
	return (light_mask & eff_layer) != 0u;
}

` + VisibilityDitherWGSL + `
fn alpha_hash_threshold(frag_xy: vec2<f32>) -> f32 {
	let p = floor(frag_xy);
	return fract(52.9829189 * fract(dot(p, vec2<f32>(0.06711056, 0.00583715))));
}

fn point_light_attenuation(dist_sq: f32, light_range: f32) -> f32 {
	let inv_d2 = 1.0 / max(dist_sq, 1e-4);
	if (light_range > 0.0) {
		let ratio = sqrt(max(dist_sq, 0.0)) / light_range;
		let ratio2 = ratio * ratio;
		let window = clamp(1.0 - ratio2 * ratio2, 0.0, 1.0);
		return inv_d2 * window * window;
	}
	return inv_d2;
}

fn spot_cone_attenuation(spot_dir: vec3<f32>, l: vec3<f32>, angle_scale: f32, angle_offset: f32) -> f32 {
	let t = clamp(dot(spot_dir, -l) * angle_scale + angle_offset, 0.0, 1.0);
	return t * t;
}

fn sample_spot_cookie(world_pos: vec3<f32>, cookie_vp: mat4x4<f32>, cookie_uv_rect: vec4<f32>) -> vec3<f32> {
	if (cookie_uv_rect.z <= 0.0 || cookie_uv_rect.w <= 0.0) {
		return vec3<f32>(1.0, 1.0, 1.0);
	}
	let clip = cookie_vp * vec4<f32>(world_pos, 1.0);
	if (clip.w <= 1e-6) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let ndc = clip.xy / clip.w;
	let uv = vec2<f32>(ndc.x * 0.5 + 0.5, 0.5 - ndc.y * 0.5);
	if (uv.x < 0.0 || uv.x > 1.0 || uv.y < 0.0 || uv.y > 1.0) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let atlas_uv = cookie_uv_rect.xy + uv * cookie_uv_rect.zw;
	return textureSampleLevel(spot_cookie_atlas, spot_cookie_sampler, atlas_uv, 0.0).rgb;
}

fn quat_rotate_vec3(q: vec4<f32>, v: vec3<f32>) -> vec3<f32> {
	let t = 2.0 * cross(q.xyz, v);
	return v + q.w * t + cross(q.xyz, t);
}

fn sample_point_cookie(world_dir: vec3<f32>, inv_rot: vec4<f32>, cookie_uv_rect: vec4<f32>) -> vec3<f32> {
	if (cookie_uv_rect.z <= 0.0 || cookie_uv_rect.w <= 0.0) {
		return vec3<f32>(1.0, 1.0, 1.0);
	}
	let d = quat_rotate_vec3(inv_rot, world_dir);
	let ax = abs(d.x);
	let ay = abs(d.y);
	let az = abs(d.z);
	var face: f32 = 0.0;
	var sc: f32 = 0.0;
	var tc: f32 = 0.0;
	var ma: f32 = 1.0;
	if (ax >= ay && ax >= az) {
		ma = ax;
		if (d.x >= 0.0) {
			face = 0.0;
			sc = -d.z;
			tc = -d.y;
		} else {
			face = 1.0;
			sc = d.z;
			tc = -d.y;
		}
	} else if (ay >= ax && ay >= az) {
		ma = ay;
		if (d.y >= 0.0) {
			face = 2.0;
			sc = d.x;
			tc = d.z;
		} else {
			face = 3.0;
			sc = d.x;
			tc = -d.z;
		}
	} else {
		ma = az;
		if (d.z >= 0.0) {
			face = 4.0;
			sc = d.x;
			tc = -d.y;
		} else {
			face = 5.0;
			sc = -d.x;
			tc = -d.y;
		}
	}
	var uv = vec2<f32>(0.5, 0.5);
	if (ma >= 1e-12) {
		uv = clamp(vec2<f32>(0.5 * (sc / ma + 1.0), 0.5 * (tc / ma + 1.0)), vec2<f32>(0.0, 0.0), vec2<f32>(1.0, 1.0));
	}
	let atlas_dims = max(vec2<f32>(textureDimensions(spot_cookie_atlas)), vec2<f32>(1.0, 1.0));
	let inv_atlas = vec2<f32>(1.0, 1.0) / atlas_dims;
	let face_origin = cookie_uv_rect.xy + vec2<f32>(face * cookie_uv_rect.z, 0.0);
	let face_span = max(cookie_uv_rect.zw - inv_atlas, vec2<f32>(0.0, 0.0));
	let atlas_uv = face_origin + 0.5 * inv_atlas + uv * face_span;
	return textureSampleLevel(spot_cookie_atlas, spot_cookie_sampler, atlas_uv, 0.0).rgb;
}

`

// PBRReflectWGSL provides the metallic-roughness and clearcoat BRDF functions without scene bindings.
const PBRReflectWGSL = `// light_specular_cut is the share of the specular and clear coat reflections to leave out of the light being shaded; whoever shades a light sets it first.
var<private> light_specular_cut: f32;

fn pbr_brdf(n: vec3<f32>, v: vec3<f32>, l: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32) -> vec3<f32> {
	let ndotl = dot(n, l);
	if (ndotl <= 0.0) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	// A shading normal facing away from v (a normal map's far slope, or an interpolated normal at a silhouette) still shades, with dot(n, v) clamped as Filament does, instead of losing all direct light.
	let ndotv = max(dot(n, v), 1e-4);
	let m = clamp(metallic, 0.0, 1.0);
	let r = clamp(roughness, 0.045, 1.0);
	let a = r * r;
	let a2 = a * a;
	let pi = 3.14159265;
	let f0 = mix(vec3<f32>(0.04, 0.04, 0.04), base_color, m);
	let h_raw = v + l;
	let h_len2 = dot(h_raw, h_raw);
	if (h_len2 <= 1e-8) {
		return (vec3<f32>(1.0, 1.0, 1.0) - f0) * (1.0 - m) * base_color / pi;
	}
	let h = h_raw / sqrt(h_len2);
	let ndoth = max(dot(n, h), 0.0);
	let vdoth = max(dot(v, h), 0.0);

	let denom = ndoth * ndoth * (a2 - 1.0) + 1.0;
	let d = a2 / (pi * denom * denom);

	let gv = ndotl * sqrt(ndotv * ndotv * (1.0 - a2) + a2);
	let gl = ndotv * sqrt(ndotl * ndotl * (1.0 - a2) + a2);
	let vis = 0.5 / max(gv + gl, 1e-6);

	let t = clamp(1.0 - vdoth, 0.0, 1.0);
	let t2 = t * t;
	let f = f0 + (vec3<f32>(1.0, 1.0, 1.0) - f0) * (t2 * t2 * t);

	let spec = d * vis * f * (1.0 - light_specular_cut);
	let diff = (vec3<f32>(1.0, 1.0, 1.0) - f) * (1.0 - m) * base_color / pi;
	return diff + spec;
}

fn pbr_apply_clearcoat(base: vec3<f32>, nc: vec3<f32>, v: vec3<f32>, l: vec3<f32>, clearcoat: f32, clearcoat_roughness: f32) -> vec3<f32> {
	let cc = clamp(clearcoat, 0.0, 1.0);
	if (cc <= 0.0) {
		return base;
	}
	let ndotl = dot(nc, l);
	if (ndotl <= 0.0) {
		return base;
	}
	let ndotv = max(dot(nc, v), 1e-4);
	let tv = clamp(1.0 - ndotv, 0.0, 1.0);
	let tv2 = tv * tv;
	let f_cc_view = 0.04 + (1.0 - 0.04) * (tv2 * tv2 * tv);
	let atten = 1.0 - cc * f_cc_view;
	let h_raw = v + l;
	let h_len2 = dot(h_raw, h_raw);
	if (h_len2 <= 1e-8) {
		return base * atten;
	}
	let h = h_raw / sqrt(h_len2);
	let ndoth = max(dot(nc, h), 0.0);
	let vdoth = max(dot(v, h), 0.0);
	let pi = 3.14159265;
	let cc_r = clamp(clearcoat_roughness, 0.045, 1.0);
	let cc_a = cc_r * cc_r;
	let cc_a2 = cc_a * cc_a;
	let cc_denom = ndoth * ndoth * (cc_a2 - 1.0) + 1.0;
	let cc_d = cc_a2 / (pi * cc_denom * cc_denom);
	let cc_gv = ndotl * sqrt(ndotv * ndotv * (1.0 - cc_a2) + cc_a2);
	let cc_gl = ndotv * sqrt(ndotl * ndotl * (1.0 - cc_a2) + cc_a2);
	let cc_vis = 0.5 / max(cc_gv + cc_gl, 1e-6);
	let th = clamp(1.0 - vdoth, 0.0, 1.0);
	let th2 = th * th;
	let cc_f = 0.04 + (1.0 - 0.04) * (th2 * th2 * th);
	let cc_spec = cc * cc_f * cc_d * cc_vis * (1.0 - light_specular_cut);
	return base * atten + vec3<f32>(cc_spec, cc_spec, cc_spec);
}

// pbr_brdf_clearcoat is pbr_brdf under a clear coat whose lobe and Fresnel attenuation use the coat normal nc, which is the geometric normal unless the coat has its own normal map (glTF KHR_materials_clearcoat: the base normal map does not apply to the coat).
fn pbr_brdf_clearcoat(n: vec3<f32>, nc: vec3<f32>, v: vec3<f32>, l: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, clearcoat: f32, clearcoat_roughness: f32) -> vec3<f32> {
	let base = pbr_brdf(n, v, l, base_color, metallic, roughness);
 return pbr_apply_clearcoat(base,nc,v,l,clearcoat,clearcoat_roughness);
}
`

const lightShadingWGSL = `fn shade_pbr_layered_shadows_ao(world_pos: vec3<f32>, normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, shadow_vis: vec3<f32>, point_vis: vec4<f32>, spot_vis: vec4<f32>, draw_layer: u32, ao: f32) -> vec3<f32> {
	let n = normalize(normal);
	let v = normalize(view_dir);
	var lo = (lights.ambient.xyz + hemisphere_fill(n)) * base_color * ao;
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
		let ndotl = max(dot(n, l), 0.0);
		var vis = vec3<f32>(1.0, 1.0, 1.0);
		if (di == 0u) {
			vis = shadow_vis;
		}
		if (ndotl > 0.0) {
			lo = lo + pbr_brdf(n, v, l, base_color, metallic, roughness) * (dl.color.xyz * vis * ndotl);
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
			let ndotl = max(dot(n, l), 0.0);
			let pvis = point_vis_for_tile(point_vis, point_shadow_tile_for_slot(pi_idx));
			if (ndotl > 0.0) {
				if (lights.point_cookie_uv[pi_idx].z > 0.0) {
					let cookie = sample_point_cookie(-l, lights.point_cookie_inv_rot[pi_idx], lights.point_cookie_uv[pi_idx]);
					lo = lo + pbr_brdf(n, v, l, base_color, metallic, roughness) * (pl.color.xyz * cookie * (atten * ndotl * pvis));
				} else {
					lo = lo + pbr_brdf(n, v, l, base_color, metallic, roughness) * (pl.color.xyz * atten * ndotl * pvis);
				}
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
			let ndotl = max(dot(n, l), 0.0);
			let svis = spot_vis_for_tile(spot_vis, spot_shadow_tile_for_slot(si));
			if (atten > 0.0 && ndotl > 0.0) {
				let cookie = sample_spot_cookie(world_pos, lights.spot_cookie_vp[si], lights.spot_cookie_uv[si]);
				lo = lo + pbr_brdf(n, v, l, base_color, metallic, roughness) * (sl.color_offset.xyz * cookie * (atten * ndotl * svis));
			}
		}
	}
	return lo;
}

fn shade_pbr_layered_spots_ao(world_pos: vec3<f32>, normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, shadow_vis: f32, point0_vis: f32, spot_vis: vec4<f32>, draw_layer: u32, ao: f32) -> vec3<f32> {
	return shade_pbr_layered_shadows_ao(world_pos, normal, view_dir, base_color, metallic, roughness, vec3<f32>(shadow_vis), vec4<f32>(point0_vis, 1.0, 1.0, 1.0), spot_vis, draw_layer, ao);
}

fn shade_pbr_layered_spots(world_pos: vec3<f32>, normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, shadow_vis: f32, point0_vis: f32, spot_vis: vec4<f32>, draw_layer: u32) -> vec3<f32> {
	return shade_pbr_layered_spots_ao(world_pos, normal, view_dir, base_color, metallic, roughness, shadow_vis, point0_vis, spot_vis, draw_layer, 1.0);
}

fn shade_pbr_layered_ao(world_pos: vec3<f32>, normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, shadow_vis: f32, point0_vis: f32, spot0_vis: f32, draw_layer: u32, ao: f32) -> vec3<f32> {
	return shade_pbr_layered_spots_ao(world_pos, normal, view_dir, base_color, metallic, roughness, shadow_vis, point0_vis, vec4<f32>(spot0_vis, 1.0, 1.0, 1.0), draw_layer, ao);
}

fn shade_pbr_layered(world_pos: vec3<f32>, normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, shadow_vis: f32, point0_vis: f32, spot0_vis: f32, draw_layer: u32) -> vec3<f32> {
	return shade_pbr_layered_spots(world_pos, normal, view_dir, base_color, metallic, roughness, shadow_vis, point0_vis, vec4<f32>(spot0_vis, 1.0, 1.0, 1.0), draw_layer);
}

fn shade_pbr_clearcoat_layered_shadows(world_pos: vec3<f32>, normal: vec3<f32>, coat_normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, clearcoat: f32, clearcoat_roughness: f32, shadow_vis: vec3<f32>, point_vis: vec4<f32>, spot_vis: vec4<f32>, draw_layer: u32, ao: f32) -> vec3<f32> {
	let cc = clamp(clearcoat, 0.0, 1.0);
	if (cc <= 0.0) {
		return shade_pbr_layered_shadows_ao(world_pos, normal, view_dir, base_color, metallic, roughness, shadow_vis, point_vis, spot_vis, draw_layer, ao);
	}
	let n = normalize(normal);
	let nc = normalize(coat_normal);
	let v = normalize(view_dir);
	let ndotv = max(dot(nc, v), 1e-4);
	let tv = clamp(1.0 - ndotv, 0.0, 1.0);
	let tv2 = tv * tv;
	let f_cc_view = 0.04 + (1.0 - 0.04) * (tv2 * tv2 * tv);
	let amb_base = lights.ambient.xyz + hemisphere_fill(n);
	let amb_coat = lights.ambient.xyz + hemisphere_fill(nc);
	var lo = (amb_base * base_color * (1.0 - cc * f_cc_view) + amb_coat * (cc * f_cc_view)) * ao;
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
		let ndotl = max(dot(n, l), 0.0);
		var vis = vec3<f32>(1.0, 1.0, 1.0);
		if (di == 0u) {
			vis = shadow_vis;
		}
		if (ndotl > 0.0) {
			lo = lo + pbr_brdf_clearcoat(n, nc, v, l, base_color, metallic, roughness, cc, clearcoat_roughness) * (dl.color.xyz * vis * ndotl);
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
			let ndotl = max(dot(n, l), 0.0);
			let pvis = point_vis_for_tile(point_vis, point_shadow_tile_for_slot(pi_idx));
			if (ndotl > 0.0) {
				if (lights.point_cookie_uv[pi_idx].z > 0.0) {
					let cookie = sample_point_cookie(-l, lights.point_cookie_inv_rot[pi_idx], lights.point_cookie_uv[pi_idx]);
					lo = lo + pbr_brdf_clearcoat(n, nc, v, l, base_color, metallic, roughness, cc, clearcoat_roughness) * (pl.color.xyz * cookie * (atten * ndotl * pvis));
				} else {
					lo = lo + pbr_brdf_clearcoat(n, nc, v, l, base_color, metallic, roughness, cc, clearcoat_roughness) * (pl.color.xyz * atten * ndotl * pvis);
				}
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
			let ndotl = max(dot(n, l), 0.0);
			let svis = spot_vis_for_tile(spot_vis, spot_shadow_tile_for_slot(si));
			if (atten > 0.0 && ndotl > 0.0) {
				let cookie = sample_spot_cookie(world_pos, lights.spot_cookie_vp[si], lights.spot_cookie_uv[si]);
				lo = lo + pbr_brdf_clearcoat(n, nc, v, l, base_color, metallic, roughness, cc, clearcoat_roughness) * (sl.color_offset.xyz * cookie * (atten * ndotl * svis));
			}
		}
	}
	return lo;
}

fn shade_pbr_clearcoat_layered_spots(world_pos: vec3<f32>, normal: vec3<f32>, coat_normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, clearcoat: f32, clearcoat_roughness: f32, shadow_vis: f32, point0_vis: f32, spot_vis: vec4<f32>, draw_layer: u32, ao: f32) -> vec3<f32> {
	return shade_pbr_clearcoat_layered_shadows(world_pos, normal, coat_normal, view_dir, base_color, metallic, roughness, clearcoat, clearcoat_roughness, vec3<f32>(shadow_vis), vec4<f32>(point0_vis, 1.0, 1.0, 1.0), spot_vis, draw_layer, ao);
}

fn shade_pbr_clearcoat_layered(world_pos: vec3<f32>, normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, clearcoat: f32, clearcoat_roughness: f32, shadow_vis: f32, point0_vis: f32, spot0_vis: f32, draw_layer: u32) -> vec3<f32> {
	return shade_pbr_clearcoat_layered_spots(world_pos, normal, normal, view_dir, base_color, metallic, roughness, clearcoat, clearcoat_roughness, shadow_vis, point0_vis, vec4<f32>(spot0_vis, 1.0, 1.0, 1.0), draw_layer, 1.0);
}

fn shade_pbr_visibility_spots(world_pos: vec3<f32>, normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, shadow_vis: f32, point0_vis: f32, spot_vis: vec4<f32>) -> vec3<f32> {
	return shade_pbr_layered_spots(world_pos, normal, view_dir, base_color, metallic, roughness, shadow_vis, point0_vis, spot_vis, 1u);
}
fn shade_pbr_visibility(world_pos: vec3<f32>, normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, shadow_vis: f32, point0_vis: f32, spot0_vis: f32) -> vec3<f32> {
	return shade_pbr_layered(world_pos, normal, view_dir, base_color, metallic, roughness, shadow_vis, point0_vis, spot0_vis, 1u);
}

fn shade_pbr_shadowed(world_pos: vec3<f32>, normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, shadow_vis: f32) -> vec3<f32> {
	return shade_pbr_visibility(world_pos, normal, view_dir, base_color, metallic, roughness, shadow_vis, 1.0, 1.0);
}

fn shade_pbr(world_pos: vec3<f32>, normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32) -> vec3<f32> {
	return shade_pbr_shadowed(world_pos, normal, view_dir, base_color, metallic, roughness, 1.0);
}
` + linearToSRGBWGSL

// linearToSRGBWGSL declares linear_to_srgb_channel and linear_to_srgb, the output encode that [LightWGSL] and [LightmapWGSL] share so lit and lightmapped draws in one pass match [LinearToSRGB].
const linearToSRGBWGSL = `
fn linear_to_srgb_channel(c: f32) -> f32 {
	let x = clamp(c, 0.0, 1.0);
	if (x <= 0.0031308) {
		return 12.92 * x;
	}
	return 1.055 * pow(x, 1.0 / 2.4) - 0.055;
}

fn linear_to_srgb(rgb: vec3<f32>) -> vec3<f32> {
	return vec3<f32>(
		linear_to_srgb_channel(rgb.x),
		linear_to_srgb_channel(rgb.y),
		linear_to_srgb_channel(rgb.z),
	);
}
`

// LitPBRWGSL is a complete, portable metallic-roughness PBR WGSL module built on [CameraWGSL],
// [LightWGSL], [MeshVertexLayout], and a per-draw [PBRDrawUniform] at [PBRDrawGroup]. Entry points
// are vs_main and fs_main; use [NewLitPBRPipeline] to create a pipeline from it. [LitPBRFogWGSL] is
// the same module with fog, and [LitPBRColoredWGSL] is the [ColoredVertexLayout] variant with glTF
// COLOR_0 vertex colors.
const LitPBRWGSL = litPBRPreludeWGSL + litPBRFragmentHeadWGSL + litPBRSRGBEndingWGSL

// LitPBRColoredWGSL is [LitPBRWGSL] taking [ColoredVertexLayout] vertices (@location(3) linear RGBA
// vertex color for glTF COLOR_0) and multiplying pbr_draw.base_color (both RGB and alpha) by
// in.color in linear space before PBR shading. [NewLitPBRPipelineWithOptions] compiles it (or the
// corresponding fog, IBL, shadow, spot-shadow, point-shadow, CSM, or linear-output variant) when
// [LitPBRPipelineOptions].VertexColors is set.
const LitPBRColoredWGSL = litPBRColoredPreludeWGSL + litPBRColoredFragmentHeadWGSL + `	var out_srgb = linear_to_srgb(lit);
` + litPBRDitherWGSL + `	return vec4<f32>(out_srgb, (pbr_draw.base_color.a * max(in.color.a, 0.0)));
}
`

// litPBRDitherWGSL applies [DrawFlagDithering]'s 8-bit debanding to out_srgb, the sRGB-encoded color an 8-bit lit PBR fragment stage is about to return; linear-output variants write to an HDR target and skip it.
const litPBRDitherWGSL = `	if ((pbr_draw.visibility.y & 4194304u) != 0u) {
		out_srgb = r3d_dither_8bit(out_srgb, in.clip.xy);
	}
`

// litPBRSRGBEndingWGSL closes a lit PBR fs_main that computed the linear color lit: it encodes lit to sRGB, applies litPBRDitherWGSL and returns it with pbr_draw.base_color.a.
const litPBRSRGBEndingWGSL = `	var out_srgb = linear_to_srgb(lit);
` + litPBRDitherWGSL + `	return vec4<f32>(out_srgb, pbr_draw.base_color.a);
}
`

// litPBRPreludeWGSL holds the declarations and vertex stage [LitPBRWGSL] and [LitPBRFogWGSL] share.
const litPBRPreludeWGSL = litPBRDeclarationsWGSL + `
struct PBRVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

@vertex
fn vs_main(in: PBRVertexIn) -> PBRVertexOut {
	var out: PBRVertexOut;
	let world = pbr_draw.model * vec4<f32>(in.pos, 1.0);
	out.clip = pbr_apply_depth_layer(camera.view_proj * world, camera.proj, bitcast<f32>(pbr_draw.visibility.w));
	out.world_pos = world.xyz;
	out.world_normal = (pbr_draw.normal_matrix * vec4<f32>(in.normal, 0.0)).xyz;
	return out;
}
`

// litPBRColoredPreludeWGSL is [litPBRPreludeWGSL] extended with [ColoredVertexLayout]'s @location(3) linear RGBA color.
const litPBRColoredPreludeWGSL = CameraWGSL + LightWGSL + pbrDepthLayerHelperWGSL + renderStateHelpersWGSL + `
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

struct PBRVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) color: vec4<f32>,
}

@vertex
fn vs_main(in: PBRVertexIn) -> PBRVertexOut {
	var out: PBRVertexOut;
	let world = pbr_draw.model * vec4<f32>(in.pos, 1.0);
	out.clip = pbr_apply_depth_layer(camera.view_proj * world, camera.proj, bitcast<f32>(pbr_draw.visibility.w));
	out.world_pos = world.xyz;
	out.world_normal = (pbr_draw.normal_matrix * vec4<f32>(in.normal, 0.0)).xyz;
	out.color = in.color;
	return out;
}
`

const pbrDepthLayerHelperWGSL = `
fn pbr_apply_depth_layer(clip: vec4<f32>, proj: mat4x4<f32>, layer: f32) -> vec4<f32> {
	if (layer == 0.0 || clip.w <= 0.0 || clip.z < 0.0 || clip.z > clip.w) {
		return clip;
	}
	let clamped = clamp(layer, -16.0, 16.0);
	var dir = -1.0;
	var dz_dd = abs(proj[2][2]);
	if (abs(proj[2][3]) > 0.5) {
		dz_dd = abs(proj[3][2]) / max(clip.w * clip.w, 1e-6);
		if (proj[3][2] > 0.0) {
			dir = 1.0;
		}
	} else if (proj[2][2] > 0.0) {
		dir = 1.0;
	}
	let min_step = select(5.0e-7, max(2.0e-6 * (clip.z / clip.w), 1.0e-9), dir > 0.0);
	let step = min(4.0e-6, max(0.01 * dz_dd, min_step));
	var out = clip;
	out.z = clamp(clip.z + dir * clamped * step * clip.w, 0.0, clip.w);
	return out;
}
`

// litPBRDeclarationsWGSL declares the camera, lights, per-draw uniform and vertex output that the plain and skinned lit PBR vertex stages share.
const litPBRDeclarationsWGSL = CameraWGSL + LightWGSL + pbrDepthLayerHelperWGSL + renderStateHelpersWGSL + `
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
}
`

// litPBRFragmentOpenWGSL opens the lit PBR fs_main and takes the world-position derivatives [DrawFlagFlatShading] needs while control flow is still uniform, before any discard.
const litPBRFragmentOpenWGSL = `
@fragment
fn fs_main(in: PBRVertexOut) -> @location(0) vec4<f32> {
` + litPBRFlatDerivativesWGSL

// litPBRFlatDerivativesWGSL takes the world-position derivatives r3d_flat_normal needs; a lit PBR fs_main runs it first, while control flow is still uniform.
const litPBRFlatDerivativesWGSL = `	let flat_dp1 = dpdx(in.world_pos);
	let flat_dp2 = dpdy(in.world_pos);
`

// litPBRFragmentNormalWGSL follows the alpha-hash discard of a lit PBR fs_main: it applies the dissolve discard, then picks the shading normal shade_n, the interpolated vertex normal or, under [DrawFlagFlatShading], the geometric face normal from litPBRFragmentOpenWGSL's derivatives.
const litPBRFragmentNormalWGSL = `	let vis_dissolve = pbr_draw.visibility.y & 65535u;
	if (vis_dissolve > 0u && visibility_dither_discard(vis_dissolve, pbr_draw.visibility.y, in.clip.xy)) {
		discard;
	}
	var shade_n = in.world_normal;
	if ((pbr_draw.visibility.y & 2097152u) != 0u) {
		let vn_len2 = dot(in.world_normal, in.world_normal);
		let safe_gn = select(vec3<f32>(0.0, 0.0, 1.0), in.world_normal / sqrt(vn_len2), vn_len2 > 1e-12);
		shade_n = r3d_flat_normal(safe_gn, flat_dp1, flat_dp2);
	}
	let view_dir = normalize(camera.eye.xyz - in.world_pos * camera.eye.w);
`

// litPBRFragmentPreambleWGSL is everything a lit PBR fs_main without vertex colors runs before lighting: the derivatives, the alpha-hash and dissolve discards, the shading normal shade_n and view_dir. The shadowed and clustered fragment heads light from it.
const litPBRFragmentPreambleWGSL = litPBRFragmentOpenWGSL + `	if ((pbr_draw.visibility.y & 65536u) != 0u && pbr_draw.base_color.a <= alpha_hash_threshold(in.clip.xy)) {
		discard;
	}
` + litPBRFragmentNormalWGSL

// litPBRFragmentHeadWGSL opens fs_main and computes the lit linear color lit; [LitPBRWGSL] and [LitPBRFogWGSL] each close it with their own return.
const litPBRFragmentHeadWGSL = litPBRFragmentPreambleWGSL + `	let lit = shade_pbr_clearcoat_layered(
		in.world_pos,
		shade_n,
		view_dir,
		pbr_draw.base_color.rgb,
		pbr_draw.pbr_params.x,
		pbr_draw.pbr_params.y,
		pbr_draw.ext_params.x,
		pbr_draw.ext_params.y,
		1.0,
		1.0,
		1.0,
		pbr_draw.visibility.x,
	) + pbr_draw.emissive.rgb;
`

// litPBRColoredFragmentHeadWGSL is [litPBRFragmentHeadWGSL] multiplying pbr_draw.base_color (RGB and alpha) by in.color, the text [litPBRWithVertexColors] makes of it.
const litPBRColoredFragmentHeadWGSL = litPBRFragmentOpenWGSL + `	if ((pbr_draw.visibility.y & 65536u) != 0u && (pbr_draw.base_color.a * max(in.color.a, 0.0)) <= alpha_hash_threshold(in.clip.xy)) {
		discard;
	}
` + litPBRFragmentNormalWGSL + `	let lit = shade_pbr_clearcoat_layered(
		in.world_pos,
		shade_n,
		view_dir,
		(pbr_draw.base_color.rgb * max(in.color.rgb, vec3<f32>(0.0))),
		pbr_draw.pbr_params.x,
		pbr_draw.pbr_params.y,
		pbr_draw.ext_params.x,
		pbr_draw.ext_params.y,
		1.0,
		1.0,
		1.0,
		pbr_draw.visibility.x,
	) + pbr_draw.emissive.rgb;
`

// litPBRWithVertexColors rewrites any [litPBRPreludeWGSL]-based lit PBR shader (plain, fog, IBL,
// directional/spot/point shadow, CSM, and their linear-output forms) to take [ColoredVertexLayout]
// and multiply pbr_draw.base_color by in.color in linear space.
func litPBRWithVertexColors(src string) string {
	out := strings.Replace(src, litPBRPreludeWGSL, litPBRColoredPreludeWGSL, 1)
	out = strings.ReplaceAll(out, "pbr_draw.base_color.rgb", "(pbr_draw.base_color.rgb * max(in.color.rgb, vec3<f32>(0.0)))")
	out = strings.ReplaceAll(out, "pbr_draw.base_color.a", "(pbr_draw.base_color.a * max(in.color.a, 0.0))")
	return out
}

// DirectionalLight is an infinitely distant light source whose parallel rays travel along Direction.
//
// Direction is the world-space travel direction of light rays (for example, (0, -1, 0) shines straight
// down onto a horizontal +Y surface); it does not need to be unit length and is normalized when shaded
// or packed for the GPU. Color is linear RGB tint (non-negative finite channels), and Intensity scales
// Color to produce linear illuminance.
type DirectionalLight struct {
	Direction math3d.Vec3
	Color     math3d.Vec3
	Intensity float32
	// LightMask selects which object render layers ([DrawItem.Layer], [scene3d.Node.Layer])
	// this light illuminates. Zero defaults to [scene3d.LayerAll] (#1370).
	LightMask uint32
	// ShadowMask selects which object render layers cast shadows for this light.
	// Zero defaults to [scene3d.LayerAll] (#1370).
	ShadowMask uint32
	// SpecularCut is the share of its specular and clear coat reflections the light leaves out, in [0, 1]: 0 reflects it as its intensity gives, and 1 lights surfaces without a highlight, as a light inside a lamp whose glowing mesh is reflected already. It changes neither the diffuse light nor shadows.
	SpecularCut float32
	// Angle is the light's angular diameter in radians, in [0, pi], for path tracers that soften its shadows with distance (lightbake.StaticLight.Angle); the rasterizer ignores it.
	Angle float32
}

// EffectiveLightMask returns l.LightMask, defaulting zero to [scene3d.LayerAll].
func (l DirectionalLight) EffectiveLightMask() uint32 { return EffectiveLightMask(l.LightMask) }

// EffectiveShadowMask returns l.ShadowMask, defaulting zero to [scene3d.LayerAll].
func (l DirectionalLight) EffectiveShadowMask() uint32 { return EffectiveLightMask(l.ShadowMask) }

// Validate reports whether l has a finite non-zero direction, finite non-negative color channels, a finite non-negative intensity and an angle in [0, pi]. Every error wraps [ErrInvalidLight].
func (l DirectionalLight) Validate() error {
	if !finite3(l.Direction) || l.Direction.LenSq() <= minLightDirLenSq {
		return fmt.Errorf("%w: directional light direction must be finite and non-zero", ErrInvalidLight)
	}
	if !validLinearColor(l.Color) {
		return fmt.Errorf("%w: directional light color must be finite and non-negative", ErrInvalidLight)
	}
	if !finite(l.Intensity) || l.Intensity < 0 {
		return fmt.Errorf("%w: directional light intensity must be finite and non-negative", ErrInvalidLight)
	}
	if !validSpecularCut(l.SpecularCut) {
		return fmt.Errorf("%w: directional light specular cut %v must be in [0, 1]", ErrInvalidLight, l.SpecularCut)
	}
	if !finite(l.Angle) || l.Angle < 0 || l.Angle > math.Pi {
		return fmt.Errorf("%w: directional light angle must be finite and in [0, pi]", ErrInvalidLight)
	}
	return nil
}

// validSpecularCut reports whether a light may have c as its SpecularCut.
func validSpecularCut(c float32) bool { return c >= 0 && c <= 1 }

// PointLight is an omnidirectional punctual emitter at Position with inverse-square falloff and an
// optional glTF KHR_lights_punctual smooth cutoff Range.
//
// Color is linear RGB tint (non-negative finite channels) and Intensity scales Color to produce linear
// radiant intensity. When Range > 0, attenuation is windowed by max(min(1 - (d/Range)^4, 1), 0)^2 / d^2
// so contribution smoothly reaches zero at Range; when Range == 0, pure inverse-square falloff 1 / d^2
// is used.
type PointLight struct {
	Position  math3d.Vec3
	Color     math3d.Vec3
	Intensity float32
	Range     float32
	// LightMask selects which object render layers ([DrawItem.Layer], [scene3d.Node.Layer])
	// this light illuminates. Zero defaults to [scene3d.LayerAll] (#1370).
	LightMask uint32
	// ShadowMask selects which object render layers cast shadows for this light.
	// Zero defaults to [scene3d.LayerAll] (#1370).
	ShadowMask uint32
	// SpecularCut is the share of its specular and clear coat reflections the light leaves out, in [0, 1]: 0 reflects it as its intensity gives, and 1 lights surfaces without a highlight, as a light inside a lamp whose glowing mesh is reflected already. It changes neither the diffuse light nor shadows.
	SpecularCut float32
	// Rotation is the optional world-space orientation of the point light (unit quaternion; zero defaults to identity), orienting [PointLight.Projector] cubemap cookies in the light's local frame.
	Rotation math3d.Quat
	// Projector is an optional cubemap cookie texture (6x1 or 1x6 strip, or 4x3 or 3x4 cross) uploaded with [TextureUpload.Projector] (or via [UploadPointCookieCubemap], [UploadPointCookieFaces], or [UploadPointCookieIES]). Its linear RGB multiplies the point light's radiance; nil leaves the light unprojected.
	Projector *GPUTexture
}

// EffectiveLightMask returns l.LightMask, defaulting zero to [scene3d.LayerAll].
func (l PointLight) EffectiveLightMask() uint32 { return EffectiveLightMask(l.LightMask) }

// EffectiveShadowMask returns l.ShadowMask, defaulting zero to [scene3d.LayerAll].
func (l PointLight) EffectiveShadowMask() uint32 { return EffectiveLightMask(l.ShadowMask) }

// Validate reports whether l has a finite position, finite non-negative color channels, finite
// non-negative intensity and range, a valid Rotation (zero or finite non-zero), and a valid cubemap
// Projector when set. Every error wraps [ErrInvalidLight].
func (l PointLight) Validate() error {
	if !finite3(l.Position) {
		return fmt.Errorf("%w: point light position must be finite", ErrInvalidLight)
	}
	if !validLinearColor(l.Color) {
		return fmt.Errorf("%w: point light color must be finite and non-negative", ErrInvalidLight)
	}
	if !finite(l.Intensity) || l.Intensity < 0 {
		return fmt.Errorf("%w: point light intensity must be finite and non-negative", ErrInvalidLight)
	}
	if !finite(l.Range) || l.Range < 0 {
		return fmt.Errorf("%w: point light range must be finite and non-negative", ErrInvalidLight)
	}
	if !validSpecularCut(l.SpecularCut) {
		return fmt.Errorf("%w: point light specular cut %v must be in [0, 1]", ErrInvalidLight, l.SpecularCut)
	}
	if err := validatePointRotation(l.Rotation); err != nil {
		return err
	}
	if l.Projector != nil {
		if !l.Projector.Valid() {
			return fmt.Errorf("%w: point light projector texture is not valid", ErrInvalidLight)
		}
		if !l.Projector.hasCookiePixels() {
			return fmt.Errorf("%w: point light projector texture has no CPU pixels; upload it with TextureUpload.Projector", ErrInvalidLight)
		}
		if err := ValidatePointCookieDimensions(int(l.Projector.width), int(l.Projector.height)); err != nil {
			return err
		}
	}
	return nil
}

// AmbientLight is a uniform isotropic fill light applied across surfaces in linear RGB space.
type AmbientLight struct {
	Color     math3d.Vec3
	Intensity float32
}

// Validate reports whether l has finite non-negative color channels and intensity. Every error wraps
// [ErrInvalidLight].
func (l AmbientLight) Validate() error {
	if !validLinearColor(l.Color) {
		return fmt.Errorf("%w: ambient light color must be finite and non-negative", ErrInvalidLight)
	}
	if !finite(l.Intensity) || l.Intensity < 0 {
		return fmt.Errorf("%w: ambient light intensity must be finite and non-negative", ErrInvalidLight)
	}
	return nil
}

// HemisphereLight is a two-color sky/ground fill light evaluated along Up in linear RGB space.
//
// Zero Up defaults to (0, 1, 0). At unit surface normal N, t = clamp(0.5 * dot(N, unitUp) + 0.5, 0, 1)
// blends GroundColor (at -Up, t=0) to SkyColor (at +Up, t=1), scaled by Intensity and applied as
// hemi * BaseColor * ao identically on GPU and CPU.
type HemisphereLight struct {
	SkyColor    math3d.Vec3
	GroundColor math3d.Vec3
	Up          math3d.Vec3
	Intensity   float32
}

// EffectiveUp returns the unit hemisphere up axis, defaulting zero-length Up to (0, 1, 0).
func (l HemisphereLight) EffectiveUp() math3d.Vec3 {
	if !finite3(l.Up) || l.Up.LenSq() <= minLightDirLenSq {
		return math3d.Vec3{Y: 1}
	}
	return l.Up.Norm()
}

// Validate reports whether l has finite non-negative sky and ground colors, a finite Up axis
// (zero defaults to (0, 1, 0)), and finite non-negative Intensity. Every error wraps [ErrInvalidLight].
func (l HemisphereLight) Validate() error {
	if !validLinearColor(l.SkyColor) {
		return fmt.Errorf("%w: hemisphere light sky color must be finite and non-negative", ErrInvalidLight)
	}
	if !validLinearColor(l.GroundColor) {
		return fmt.Errorf("%w: hemisphere light ground color must be finite and non-negative", ErrInvalidLight)
	}
	if !finite3(l.Up) {
		return fmt.Errorf("%w: hemisphere light up axis must be finite", ErrInvalidLight)
	}
	if !finite(l.Intensity) || l.Intensity < 0 {
		return fmt.Errorf("%w: hemisphere light intensity must be finite and non-negative", ErrInvalidLight)
	}
	return nil
}

// Evaluate returns the linear RGB hemisphere fill radiance at surface normal normal, matching
// hemisphere_fill in [LightWGSL]. Degenerate normals evaluate at the horizon (t = 0.5).
func (l HemisphereLight) Evaluate(normal math3d.Vec3) math3d.Vec3 {
	if !finite(l.Intensity) || l.Intensity <= 0 {
		return math3d.Vec3{}
	}
	up := l.EffectiveUp()
	t := float32(0.5)
	if lenSq := normal.LenSq(); finite(lenSq) && lenSq > minLightDirLenSq {
		n := normal.Scale(float32(1.0 / math.Sqrt(float64(lenSq))))
		t = clamp01(0.5*n.Dot(up) + 0.5)
	}
	return math3d.Vec3{
		X: (l.GroundColor.X + (l.SkyColor.X-l.GroundColor.X)*t) * l.Intensity,
		Y: (l.GroundColor.Y + (l.SkyColor.Y-l.GroundColor.Y)*t) * l.Intensity,
		Z: (l.GroundColor.Z + (l.SkyColor.Z-l.GroundColor.Z)*t) * l.Intensity,
	}
}

// LightRig holds the active lights for a 3D scene: an ambient fill, an optional sky/ground hemisphere fill, up to [MaxDirectionalLights] directional lights, up to [MaxPointLights] point lights, and up to [MaxSpotLights] spot lights, all shaded together by one pass.
type LightRig struct {
	Ambient     AmbientLight
	Hemisphere  HemisphereLight
	Directional []DirectionalLight
	Point       []PointLight
	Spot        []SpotLight
	// SpotShadowTiles optionally maps each Spot[i] to a [SpotShadowAtlas] tile in [0, MaxShadowedSpotLights-1], or -1 for unshadowed. When nil, slots 0..MaxShadowedSpotLights-1 map to tiles 0..MaxShadowedSpotLights-1 and slots beyond are unshadowed; when non-nil, only slots with an entry in [0, MaxShadowedSpotLights-1] sample a tile (slots past len(SpotShadowTiles) or set to -1 are unshadowed).
	SpotShadowTiles []int32
	// PointShadowTiles optionally maps each Point[i] to a [PointShadowAtlas] tile in [0, MaxShadowedPointLights-1], or -1 for unshadowed. When nil, slots 0..MaxShadowedPointLights-1 map to tiles 0..MaxShadowedPointLights-1 and slots beyond are unshadowed; when non-nil, only slots with an entry in [0, MaxShadowedPointLights-1] sample a tile.
	PointShadowTiles []int32
}

// pointShadowTile returns the shadow atlas tile index in [0, MaxShadowedPointLights-1] for Point[i], or -1 when unshadowed.
func (r LightRig) pointShadowTile(i int) int32 {
	if i < 0 || i >= MaxPointLights {
		return -1
	}
	if r.PointShadowTiles == nil {
		if i < MaxShadowedPointLights {
			return int32(i)
		}
		return -1
	}
	if i >= len(r.PointShadowTiles) {
		return -1
	}
	tile := r.PointShadowTiles[i]
	if tile < 0 || tile >= MaxShadowedPointLights {
		return -1
	}
	return tile
}

// spotShadowTile returns the shadow atlas tile index in [0, MaxShadowedSpotLights-1] for Spot[i], or -1 when unshadowed.
func (r LightRig) spotShadowTile(i int) int32 {
	if i < 0 || i >= MaxSpotLights {
		return -1
	}
	if r.SpotShadowTiles == nil {
		if i < MaxShadowedSpotLights {
			return int32(i)
		}
		return -1
	}
	if i >= len(r.SpotShadowTiles) {
		return -1
	}
	tile := r.SpotShadowTiles[i]
	if tile < 0 || tile >= MaxShadowedSpotLights {
		return -1
	}
	return tile
}

// Validate checks ambient, hemisphere, directional, point, and spot lights and enforces [MaxDirectionalLights], [MaxPointLights], and [MaxSpotLights]. Every error wraps [ErrInvalidLight].
func (r LightRig) Validate() error {
	if err := r.Ambient.Validate(); err != nil {
		return err
	}
	if err := r.Hemisphere.Validate(); err != nil {
		return err
	}
	if len(r.Directional) > MaxDirectionalLights {
		return fmt.Errorf("%w: %d directional lights exceed MaxDirectionalLights (%d)", ErrInvalidLight, len(r.Directional), MaxDirectionalLights)
	}
	for i, dl := range r.Directional {
		if err := dl.Validate(); err != nil {
			return fmt.Errorf("%w: directional[%d]: %w", ErrInvalidLight, i, err)
		}
	}
	if len(r.Point) > MaxPointLights {
		return fmt.Errorf("%w: %d point lights exceed MaxPointLights (%d)", ErrInvalidLight, len(r.Point), MaxPointLights)
	}
	for i, pl := range r.Point {
		if err := pl.Validate(); err != nil {
			return fmt.Errorf("%w: point[%d]: %w", ErrInvalidLight, i, err)
		}
	}
	if len(r.Spot) > MaxSpotLights {
		return fmt.Errorf("%w: %d spot lights exceed MaxSpotLights (%d)", ErrInvalidLight, len(r.Spot), MaxSpotLights)
	}
	for i, sl := range r.Spot {
		if err := sl.Validate(); err != nil {
			return fmt.Errorf("%w: spot[%d]: %w", ErrInvalidLight, i, err)
		}
	}
	if len(r.SpotShadowTiles) > MaxSpotLights {
		return fmt.Errorf("%w: %d spot shadow tiles exceed MaxSpotLights (%d)", ErrInvalidLight, len(r.SpotShadowTiles), MaxSpotLights)
	}
	for i, tile := range r.SpotShadowTiles {
		if tile < -1 || tile >= MaxShadowedSpotLights {
			return fmt.Errorf("%w: spot shadow tile[%d] = %d must be in [-1, %d]", ErrInvalidLight, i, tile, MaxShadowedSpotLights-1)
		}
	}
	if len(r.PointShadowTiles) > MaxPointLights {
		return fmt.Errorf("%w: %d point shadow tiles exceed MaxPointLights (%d)", ErrInvalidLight, len(r.PointShadowTiles), MaxPointLights)
	}
	for i, tile := range r.PointShadowTiles {
		if tile < -1 || tile >= MaxShadowedPointLights {
			return fmt.Errorf("%w: point shadow tile[%d] = %d must be in [-1, %d]", ErrInvalidLight, i, tile, MaxShadowedPointLights-1)
		}
	}
	return nil
}

// UniformDataSize returns the byte length [LightRig.AppendUniformData] appends ([LightUniformSize]).
func (r LightRig) UniformDataSize() int { return LightUniformSize }

// AppendUniformData appends r's lights to dst in the little-endian std140/WGSL layout of [LightWGSL]
// and returns the extended slice. It allocates only when dst lacks capacity for [LightUniformSize]
// more bytes. Call [LightRig.Validate] first: lights beyond [MaxDirectionalLights], [MaxPointLights] or [MaxSpotLights] are omitted, and a directional or spot light with a degenerate direction writes zero radiance.
func (r LightRig) AppendUniformData(dst []byte) []byte {
	const (
		offDir           = 32
		offPoint         = offDir + MaxDirectionalLights*32
		offSpot          = offPoint + MaxPointLights*32
		offDirMasks      = offSpot + MaxSpotLights*48
		offPointMasks    = offDirMasks + MaxDirectionalLights*4
		offSpotMasks     = offPointMasks + MaxPointLights*4
		offSpotCookieVP  = offSpotMasks + MaxSpotLights*4
		offSpotCookieUV  = offSpotCookieVP + MaxSpotLights*64
		offPtCookieInvRt = offSpotCookieUV + MaxSpotLights*16
		offPtCookieUV    = offPtCookieInvRt + MaxPointLights*16
		offHemiSky       = offPtCookieUV + MaxPointLights*16
		offHemiGround    = offHemiSky + 16
		offHemiUp        = offHemiGround + 16
		offSpecularCuts  = offHemiUp + 16
	)

	start := len(dst)
	dst = grow(dst, LightUniformSize)
	out := dst[start : start+LightUniformSize]
	clear(out)
	_ = out[LightUniformSize-1]

	amb := r.Ambient.Color.Scale(r.Ambient.Intensity)
	putVec4(out[0:16], math3d.Vec4{X: amb.X, Y: amb.Y, Z: amb.Z, W: r.Ambient.Intensity})

	nDir := min(len(r.Directional), MaxDirectionalLights)
	nPt := min(len(r.Point), MaxPointLights)
	nSpot := min(len(r.Spot), MaxSpotLights)
	binary.LittleEndian.PutUint32(out[16:20], uint32(nDir))
	binary.LittleEndian.PutUint32(out[20:24], uint32(nPt))
	binary.LittleEndian.PutUint32(out[24:28], uint32(nSpot))

	if r.SpotShadowTiles != nil {
		packed := uint32(0x80000000)
		for i := range min(len(r.SpotShadowTiles), MaxSpotLights) {
			tile := r.SpotShadowTiles[i]
			if tile >= 0 && tile < MaxShadowedSpotLights {
				packed |= uint32(tile+1) << (uint32(i) * 3)
			}
		}
		binary.LittleEndian.PutUint32(out[28:32], packed)
	}

	for i := range nDir {
		dl := r.Directional[i]
		binary.LittleEndian.PutUint32(out[offDirMasks+i*4:], dl.EffectiveLightMask())
		binary.LittleEndian.PutUint32(out[offSpecularCuts+i*4:], math.Float32bits(dl.SpecularCut))
		lenSq := dl.Direction.LenSq()
		if lenSq <= minLightDirLenSq {
			continue
		}
		invLen := float32(1.0 / math.Sqrt(float64(lenSq)))
		toLight := dl.Direction.Scale(-invLen)
		col := dl.Color.Scale(dl.Intensity)
		o := offDir + i*32
		putVec4(out[o:], math3d.Vec4{X: toLight.X, Y: toLight.Y, Z: toLight.Z})
		putVec4(out[o+16:], math3d.Vec4{X: col.X, Y: col.Y, Z: col.Z, W: dl.Intensity})
	}

	for i := range nPt {
		pl := r.Point[i]
		binary.LittleEndian.PutUint32(out[offPointMasks+i*4:], pl.EffectiveLightMask())
		binary.LittleEndian.PutUint32(out[offSpecularCuts+(MaxDirectionalLights+i)*4:], math.Float32bits(pl.SpecularCut))
		col := pl.Color.Scale(pl.Intensity)
		o := offPoint + i*32
		putVec4(out[o:], math3d.Vec4{X: pl.Position.X, Y: pl.Position.Y, Z: pl.Position.Z, W: pl.Range})
		putVec4(out[o+16:], math3d.Vec4{X: col.X, Y: col.Y, Z: col.Z, W: pl.Intensity})
		if pl.Projector != nil {
			putVec4(out[offPtCookieInvRt+i*16:], math3d.Vec4(pointCookieInvRot(pl.Rotation)))
		}
	}

	for i := range nSpot {
		sl := r.Spot[i]
		binary.LittleEndian.PutUint32(out[offSpotMasks+i*4:], sl.EffectiveLightMask())
		binary.LittleEndian.PutUint32(out[offSpecularCuts+(MaxDirectionalLights+MaxPointLights+i)*4:], math.Float32bits(sl.SpecularCut))
		dir, ok := spotUnitDirection(sl)
		if !ok {
			continue
		}
		scale, offset := sl.ConeScaleOffset()
		col := sl.Color.Scale(sl.Intensity)
		o := offSpot + i*48
		putVec4(out[o:], math3d.Vec4{X: sl.Position.X, Y: sl.Position.Y, Z: sl.Position.Z, W: sl.Range})
		putVec4(out[o+16:], math3d.Vec4{X: dir.X, Y: dir.Y, Z: dir.Z, W: scale})
		putVec4(out[o+32:], math3d.Vec4{X: col.X, Y: col.Y, Z: col.Z, W: offset})
		if sl.Projector != nil {
			vp := SpotCookieViewProj(sl)
			putMat4(out[offSpotCookieVP+i*64:], &vp)
		}
	}

	var hemiGndW, hemiUpW float32
	if r.PointShadowTiles != nil {
		p0, p1 := uint32(0x20000000), uint32(0x20000000)
		for i := range min(len(r.PointShadowTiles), MaxPointLights) {
			tile := r.PointShadowTiles[i]
			if tile >= 0 && tile < MaxShadowedPointLights {
				if i < 8 {
					p0 |= uint32(tile+1) << (uint32(i) * 3)
				} else {
					p1 |= uint32(tile+1) << (uint32(i-8) * 3)
				}
			}
		}
		hemiGndW = math.Float32frombits(p0)
		hemiUpW = math.Float32frombits(p1)
	}
	if finite(r.Hemisphere.Intensity) && r.Hemisphere.Intensity > 0 {
		sky := r.Hemisphere.SkyColor.Scale(r.Hemisphere.Intensity)
		gnd := r.Hemisphere.GroundColor.Scale(r.Hemisphere.Intensity)
		putVec4(out[offHemiSky:], math3d.Vec4{X: sky.X, Y: sky.Y, Z: sky.Z, W: r.Hemisphere.Intensity})
		putVec4(out[offHemiGround:], math3d.Vec4{X: gnd.X, Y: gnd.Y, Z: gnd.Z, W: hemiGndW})
	} else if hemiGndW != 0 {
		binary.LittleEndian.PutUint32(out[offHemiGround+12:], math.Float32bits(hemiGndW))
	}
	hemiUp := r.Hemisphere.EffectiveUp()
	putVec4(out[offHemiUp:], math3d.Vec4{X: hemiUp.X, Y: hemiUp.Y, Z: hemiUp.Z, W: hemiUpW})
	return dst
}

// GPUDirectionalLight is the 32-byte GPU uniform representation of one [DirectionalLight].
type GPUDirectionalLight struct {
	// ToLight holds the unit vector pointing from the surface toward the light (-normalize(Direction)) in xyz.
	ToLight math3d.Vec4
	// Color holds premultiplied linear radiance (Color * Intensity) in rgb and Intensity in w.
	Color math3d.Vec4
}

// GPUPointLight is the 32-byte GPU uniform representation of one [PointLight].
type GPUPointLight struct {
	// PositionRange holds world-space Position in xyz and Range in w (0 for unbounded falloff).
	PositionRange math3d.Vec4
	// Color holds premultiplied linear radiant intensity (Color * Intensity) in rgb and Intensity in w.
	Color math3d.Vec4
}

// GPUSpotLight is the 48-byte GPU uniform representation of one [SpotLight].
type GPUSpotLight struct {
	// PositionRange holds world-space Position in xyz and Range in w (0 for unbounded falloff).
	PositionRange math3d.Vec4
	// DirectionScale holds the unit cone direction in xyz and the angular scale from [SpotLight.ConeScaleOffset] in w.
	DirectionScale math3d.Vec4
	// ColorOffset holds premultiplied linear radiant intensity (Color * Intensity) in rgb and the angular offset from [SpotLight.ConeScaleOffset] in w.
	ColorOffset math3d.Vec4
}

// LightUniforms is the fixed-size, 16-byte-aligned GPU uniform payload matching [LightWGSL].
type LightUniforms struct {
	// Ambient holds premultiplied linear ambient radiance (Color * Intensity) in rgb and Intensity in w.
	Ambient          math3d.Vec4
	DirectionalCount uint32
	PointCount       uint32
	SpotCount        uint32
	// SpotShadowTilesPacked encodes optional explicit per-spot shadow atlas tile indices in counts.w: 0 means default identity mapping (slot i -> tile i for i < MaxShadowedSpotLights), while bit 31 set means 3-bit codes per slot i in bits [3*i..3*i+2] (0 = unshadowed, 1..4 = tiles 0..3).
	SpotShadowTilesPacked uint32
	Directional           [MaxDirectionalLights]GPUDirectionalLight
	Point                 [MaxPointLights]GPUPointLight
	Spot                  [MaxSpotLights]GPUSpotLight
	// DirectionalMasks, PointMasks, and SpotMasks hold the effective 32-bit render
	// layer masks of the active lights (zero defaults to scene3d.LayerAll during packing).
	DirectionalMasks [MaxDirectionalLights]uint32
	PointMasks       [MaxPointLights]uint32
	SpotMasks        [MaxSpotLights]uint32
	// SpotCookieVP holds the perspective cookie projection matrix for each active spot light with a Projector.
	SpotCookieVP [MaxSpotLights]math3d.Mat4
	// SpotCookieUV holds each spot light's cookie atlas UV rect (uMin, vMin, uSpan, vSpan), or zero when unprojected.
	SpotCookieUV [MaxSpotLights]math3d.Vec4
	// PointCookieInvRot holds the unit inverse world rotation quaternion (x, y, z, w) for each active point light with a Projector.
	PointCookieInvRot [MaxPointLights]math3d.Vec4
	// PointCookieUV holds each point light's cubemap cookie atlas strip rect (uBase, vBase, faceStrideU, faceStrideV), or zero when unprojected.
	PointCookieUV [MaxPointLights]math3d.Vec4
	// HemiSky holds premultiplied linear sky radiance (SkyColor * Intensity) in rgb and Intensity in w (0 when disabled).
	HemiSky math3d.Vec4
	// HemiGround holds premultiplied linear ground radiance (GroundColor * Intensity) in rgb; w holds bit-packed PointShadowTiles for slots 0..7 when explicit.
	HemiGround math3d.Vec4
	// HemiUp holds the unit hemisphere up axis in xyz (defaulting to (0, 1, 0)); w holds bit-packed PointShadowTiles for slots 8..15 when explicit.
	HemiUp math3d.Vec4
	// SpecularCuts holds the SpecularCut of the directional lights, then of the point lights and then of the spot lights, each kind in all its slots.
	SpecularCuts [MaxDirectionalLights + MaxPointLights + MaxSpotLights]float32
}

// NewLightUniforms validates rig and packs it into a GPU-ready [LightUniforms].
func NewLightUniforms(rig LightRig) (LightUniforms, error) {
	if err := rig.Validate(); err != nil {
		return LightUniforms{}, err
	}
	return packLightUniforms(rig), nil
}

func packLightUniforms(rig LightRig) LightUniforms {
	var u LightUniforms
	amb := rig.Ambient.Color.Scale(rig.Ambient.Intensity)
	u.Ambient = math3d.Vec4{X: amb.X, Y: amb.Y, Z: amb.Z, W: rig.Ambient.Intensity}
	hemiUp := rig.Hemisphere.EffectiveUp()
	u.HemiUp = math3d.Vec4{X: hemiUp.X, Y: hemiUp.Y, Z: hemiUp.Z}
	if finite(rig.Hemisphere.Intensity) && rig.Hemisphere.Intensity > 0 {
		sky := rig.Hemisphere.SkyColor.Scale(rig.Hemisphere.Intensity)
		gnd := rig.Hemisphere.GroundColor.Scale(rig.Hemisphere.Intensity)
		u.HemiSky = math3d.Vec4{X: sky.X, Y: sky.Y, Z: sky.Z, W: rig.Hemisphere.Intensity}
		u.HemiGround = math3d.Vec4{X: gnd.X, Y: gnd.Y, Z: gnd.Z}
	}

	nDir := min(len(rig.Directional), MaxDirectionalLights)
	u.DirectionalCount = uint32(nDir)
	for i := range nDir {
		dl := rig.Directional[i]
		u.DirectionalMasks[i] = dl.EffectiveLightMask()
		u.SpecularCuts[i] = dl.SpecularCut
		lenSq := dl.Direction.LenSq()
		if lenSq <= minLightDirLenSq {
			continue
		}
		invLen := float32(1.0 / math.Sqrt(float64(lenSq)))
		toLight := dl.Direction.Scale(-invLen)
		col := dl.Color.Scale(dl.Intensity)
		u.Directional[i] = GPUDirectionalLight{
			ToLight: math3d.Vec4{X: toLight.X, Y: toLight.Y, Z: toLight.Z},
			Color:   math3d.Vec4{X: col.X, Y: col.Y, Z: col.Z, W: dl.Intensity},
		}
	}

	nPt := min(len(rig.Point), MaxPointLights)
	u.PointCount = uint32(nPt)
	if rig.PointShadowTiles != nil {
		// Bit 29 (0x20000000) sets a non-subnormal finite float32 exponent (64/65) so GPUs with FTZ preserve all 24 payload bits (8 slots x 3 bits).
		p0, p1 := uint32(0x20000000), uint32(0x20000000)
		for i := range min(len(rig.PointShadowTiles), MaxPointLights) {
			tile := rig.PointShadowTiles[i]
			if tile >= 0 && tile < MaxShadowedPointLights {
				if i < 8 {
					p0 |= uint32(tile+1) << (uint32(i) * 3)
				} else {
					p1 |= uint32(tile+1) << (uint32(i-8) * 3)
				}
			}
		}
		u.HemiGround.W = math.Float32frombits(p0)
		u.HemiUp.W = math.Float32frombits(p1)
	}
	for i := range nPt {
		pl := rig.Point[i]
		u.PointMasks[i] = pl.EffectiveLightMask()
		u.SpecularCuts[MaxDirectionalLights+i] = pl.SpecularCut
		col := pl.Color.Scale(pl.Intensity)
		u.Point[i] = GPUPointLight{
			PositionRange: math3d.Vec4{X: pl.Position.X, Y: pl.Position.Y, Z: pl.Position.Z, W: pl.Range},
			Color:         math3d.Vec4{X: col.X, Y: col.Y, Z: col.Z, W: pl.Intensity},
		}
		if pl.Projector != nil {
			u.PointCookieInvRot[i] = math3d.Vec4(pointCookieInvRot(pl.Rotation))
		}
	}

	nSpot := min(len(rig.Spot), MaxSpotLights)
	u.SpotCount = uint32(nSpot)
	if rig.SpotShadowTiles != nil {
		packed := uint32(0x80000000)
		for i := range min(len(rig.SpotShadowTiles), MaxSpotLights) {
			tile := rig.SpotShadowTiles[i]
			if tile >= 0 && tile < MaxShadowedSpotLights {
				packed |= uint32(tile+1) << (uint32(i) * 3)
			}
		}
		u.SpotShadowTilesPacked = packed
	}
	for i := range nSpot {
		sl := rig.Spot[i]
		u.SpotMasks[i] = sl.EffectiveLightMask()
		u.SpecularCuts[MaxDirectionalLights+MaxPointLights+i] = sl.SpecularCut
		dir, ok := spotUnitDirection(sl)
		if !ok {
			continue
		}
		scale, offset := sl.ConeScaleOffset()
		col := sl.Color.Scale(sl.Intensity)
		u.Spot[i] = GPUSpotLight{
			PositionRange:  math3d.Vec4{X: sl.Position.X, Y: sl.Position.Y, Z: sl.Position.Z, W: sl.Range},
			DirectionScale: math3d.Vec4{X: dir.X, Y: dir.Y, Z: dir.Z, W: scale},
			ColorOffset:    math3d.Vec4{X: col.X, Y: col.Y, Z: col.Z, W: offset},
		}
		if sl.Projector != nil {
			u.SpotCookieVP[i] = SpotCookieViewProj(sl)
		}
	}
	return u
}

// spotUnitDirection returns sl's normalized cone direction, or false when it is degenerate.
func spotUnitDirection(sl SpotLight) (math3d.Vec3, bool) {
	lenSq := sl.Direction.LenSq()
	if lenSq <= minLightDirLenSq {
		return math3d.Vec3{}, false
	}
	return sl.Direction.Scale(float32(1.0 / math.Sqrt(float64(lenSq)))), true
}

// Encode writes u into dst as the little-endian std140/WGSL block [LightWGSL] declares and returns
// dst[:LightUniformSize] without allocating. It panics if len(dst) < LightUniformSize, whatever dst's
// capacity.
func (u *LightUniforms) Encode(dst []byte) []byte {
	if len(dst) < LightUniformSize {
		panic("render3d: LightUniforms.Encode: dst shorter than LightUniformSize")
	}
	dst = dst[:LightUniformSize]
	_ = dst[LightUniformSize-1]
	putVec4(dst[0:16], u.Ambient)
	binary.LittleEndian.PutUint32(dst[16:20], u.DirectionalCount)
	binary.LittleEndian.PutUint32(dst[20:24], u.PointCount)
	binary.LittleEndian.PutUint32(dst[24:28], u.SpotCount)
	binary.LittleEndian.PutUint32(dst[28:32], u.SpotShadowTilesPacked)
	off := 32
	for i := range MaxDirectionalLights {
		putVec4(dst[off:], u.Directional[i].ToLight)
		putVec4(dst[off+16:], u.Directional[i].Color)
		off += 32
	}
	for i := range MaxPointLights {
		putVec4(dst[off:], u.Point[i].PositionRange)
		putVec4(dst[off+16:], u.Point[i].Color)
		off += 32
	}
	for i := range MaxSpotLights {
		putVec4(dst[off:], u.Spot[i].PositionRange)
		putVec4(dst[off+16:], u.Spot[i].DirectionScale)
		putVec4(dst[off+32:], u.Spot[i].ColorOffset)
		off += 48
	}
	for i := range MaxDirectionalLights {
		binary.LittleEndian.PutUint32(dst[off:], u.DirectionalMasks[i])
		off += 4
	}
	for i := range MaxPointLights {
		binary.LittleEndian.PutUint32(dst[off:], u.PointMasks[i])
		off += 4
	}
	for i := range MaxSpotLights {
		binary.LittleEndian.PutUint32(dst[off:], u.SpotMasks[i])
		off += 4
	}
	for i := range MaxSpotLights {
		putMat4(dst[off:], &u.SpotCookieVP[i])
		off += 64
	}
	for i := range MaxSpotLights {
		putVec4(dst[off:], u.SpotCookieUV[i])
		off += 16
	}
	for i := range MaxPointLights {
		putVec4(dst[off:], u.PointCookieInvRot[i])
		off += 16
	}
	for i := range MaxPointLights {
		putVec4(dst[off:], u.PointCookieUV[i])
		off += 16
	}
	putVec4(dst[off:], u.HemiSky)
	off += 16
	putVec4(dst[off:], u.HemiGround)
	off += 16
	putVec4(dst[off:], u.HemiUp)
	off += 16
	for _, c := range u.SpecularCuts {
		binary.LittleEndian.PutUint32(dst[off:], math.Float32bits(c))
		off += 4
	}
	return dst
}

// LightBufferOptions configures [NewLightBuffer].
type LightBufferOptions struct {
	// Label names the buffer, bind group layout and bind group in GPU capture tools.
	Label string
	// Retained keeps a CPU copy of the uniform buffer and cookie atlas so NSGo automatically recreates them,
	// its bind group layout, and its bind group after a device loss (see [gpu.BufferDesc].Retained).
	Retained bool
	// CookieTileSize sets the width and height in texels of each tile in the spot light projector cookie atlas (0 uses [DefaultCookieTileSize], 256). Non-zero values must be a power of two in [MinCookieTileSize, MaxCookieTileSize].
	CookieTileSize uint32
}

// GPULightBuffer holds a scene's [LightRig] uniform buffer and spot cookie atlas on a GPU device together with the bind group
// layout and bind group that expose them to shaders at [LightGroup].
//
// Create it once when the device is ready, call [GPULightBuffer.Update] whenever the scene lights change,
// and bind [GPULightBuffer.BindGroup] at [LightGroup] (or call [GPULightBuffer.Bind]). Pipelines list
// [GPULightBuffer.Layout] at [LightGroup] in their PipelineDesc.Layouts. Its resources belong to the
// scope passed to [NewLightBuffer] and are released with it, or earlier by Close.
type GPULightBuffer struct {
	cx            *core.Scope
	groupScope    *core.Scope
	dev           *gpu.Device
	label         string
	retained      bool
	buf           *gpu.Buffer
	cookies       *spotCookieAtlas
	layout        *gpu.BindGroupLayout
	group         *gpu.BindGroup
	groupEpoch    uint64
	retiredGroups []retiredCookieGroup
	scratch       [LightUniformSize]byte
}

// NewLightBuffer validates initial and creates a light uniform buffer, projector cookie atlas, bind group layout, and bind group
// on dev, scoped to cx (nil for resources closed manually). A malformed rig or CookieTileSize returns an error wrapping
// [ErrInvalidLight] before any GPU resource is created.
func NewLightBuffer(cx *core.Scope, dev *gpu.Device, initial LightRig, opts LightBufferOptions) (*GPULightBuffer, error) {
	u, err := NewLightUniforms(initial)
	if err != nil {
		return nil, err
	}
	if !validCookieTileSize(opts.CookieTileSize) {
		return nil, fmt.Errorf("%w: cookie tile size %d must be 0 or a power of two in [%d, %d]", ErrInvalidLight, opts.CookieTileSize, MinCookieTileSize, MaxCookieTileSize)
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: disposed scope"}
	}
	label := opts.Label
	if label == "" {
		label = "render3d.lights"
	}
	preallocateSpot := opts.CookieTileSize > 0
	if !preallocateSpot {
		for i := range min(len(initial.Spot), MaxSpotLights) {
			if initial.Spot[i].Projector != nil {
				preallocateSpot = true
				break
			}
		}
	}
	preallocateCube := false
	for i := range min(len(initial.Point), MaxPointLights) {
		if initial.Point[i].Projector != nil {
			preallocateCube = true
			break
		}
	}
	cookies, err := newSpotCookieAtlas(cx, dev, opts.CookieTileSize, preallocateSpot, preallocateCube, false, opts.Retained, label+".cookies")
	if err != nil {
		return nil, err
	}
	pointUVs, spotUVs, _, err := cookies.pack(dev, initial.Point, initial.Spot, nil)
	if err != nil {
		_ = cookies.close()
		return nil, err
	}
	u.PointCookieUV = pointUVs
	u.SpotCookieUV = spotUVs

	b := &GPULightBuffer{cx: cx, dev: dev, label: label, retained: opts.Retained, cookies: cookies}
	u.Encode(b.scratch[:])

	var buf *gpu.Buffer
	runInScope(cx, func() {
		buf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
			Label:    label,
			Size:     LightUniformSize,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Data:     b.scratch[:],
			Retained: opts.Retained,
		})
	})
	if err != nil {
		_ = cookies.close()
		return nil, err
	}
	var layout *gpu.BindGroupLayout
	runInScope(cx, func() {
		layout, err = dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
			Label: label,
			Entries: []gpu.BindGroupLayoutEntry{
				{
					Binding:    0,
					Visibility: gpu.StageVertex | gpu.StageFragment,
					Type:       gpu.BindingUniform,
				},
				{
					Binding:    1,
					Visibility: gpu.StageFragment,
					Type:       gpu.BindingTexture,
				},
				{
					Binding:    2,
					Visibility: gpu.StageFragment,
					Type:       gpu.BindingSampler,
				},
			},
		})
	})
	if err != nil {
		_ = buf.Close()
		_ = cookies.close()
		return nil, err
	}
	groupScope := ownedChildScope(cx)
	var group *gpu.BindGroup
	runInScope(groupScope, func() {
		group, err = dev.CreateBindGroupDesc(groupScope, gpu.BindGroupDesc{
			Label:  label,
			Layout: layout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: buf, Size: LightUniformSize},
				{Binding: 1, Texture: cookies.texture()},
				{Binding: 2, Sampler: cookies.samplerHandle()},
			},
		})
	})
	if err != nil {
		if groupScope != nil {
			groupScope.Dispose()
		}
		_ = layout.Close()
		_ = buf.Close()
		_ = cookies.close()
		return nil, err
	}
	b.buf = buf
	b.layout = layout
	b.group = group
	b.groupScope = groupScope
	b.groupEpoch = cookies.epoch
	return b, nil
}

// BeginFrame releases any retired cookie atlas textures and bind groups from earlier frames so in-flight passes recorded in the previous encoder never reference destroyed GPU handles.
func (b *GPULightBuffer) BeginFrame() {
	if b == nil {
		return
	}
	_ = flushRetiredCookieGroups(&b.retiredGroups)
	if b.cookies != nil {
		_ = b.cookies.flushRetired()
	}
}

// Update validates rig and uploads it into the uniform buffer (and packs any new spot or point projector cookies into the atlas) without allocating into Go heap memory in steady state
// beyond the copy gpu.Device.WriteBuffer queues. Pass the current *gpu.Device (such as frame.Device())
// so updates continue working after a retained device-loss recovery, or pass nil to reuse the device
// from creation or the previous Update.
func (b *GPULightBuffer) Update(dev *gpu.Device, rig LightRig) error {
	u, err := NewLightUniforms(rig)
	if err != nil {
		return err
	}
	if !b.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: light buffer is not valid"}
	}
	target := dev
	if target == nil {
		target = b.dev
	} else {
		b.dev = dev
	}
	if target == nil || target.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	pointUVs, spotUVs, _, err := b.cookies.pack(target, rig.Point, rig.Spot, nil)
	if err != nil {
		return err
	}
	if b.groupEpoch != b.cookies.epoch {
		if b.cx != nil && b.cx.Disposed() {
			return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: disposed scope"}
		}
		newScope := ownedChildScope(b.cx)
		var bg *gpu.BindGroup
		runInScope(newScope, func() {
			bg, err = target.CreateBindGroupDesc(newScope, gpu.BindGroupDesc{
				Label:  b.label,
				Layout: b.layout,
				Entries: []gpu.BindGroupEntry{
					{Binding: 0, Buffer: b.buf, Size: LightUniformSize},
					{Binding: 1, Texture: b.cookies.texture()},
					{Binding: 2, Sampler: b.cookies.samplerHandle()},
				},
			})
		})
		if err != nil {
			if newScope != nil {
				newScope.Dispose()
			}
			return err
		}
		if b.group != nil {
			b.retiredGroups = append(b.retiredGroups, retiredCookieGroup{group: b.group, scope: b.groupScope})
		}
		b.group = bg
		b.groupScope = newScope
		b.groupEpoch = b.cookies.epoch
	}
	u.PointCookieUV = pointUVs
	u.SpotCookieUV = spotUVs
	target.WriteBuffer(b.buf, 0, u.Encode(b.scratch[:]))
	return nil
}

// Valid reports whether the buffer, cookie atlas, bind group layout, and bind group are all open and live.
func (b *GPULightBuffer) Valid() bool {
	return b != nil && b.buf.Valid() && b.cookies.valid() && b.layout.Valid() && b.group.Valid()
}

// CookieAtlasUploads returns the cumulative number of projector cookie uploads (spot tiles and point cubemap strips) into b's cookie atlas.
func (b *GPULightBuffer) CookieAtlasUploads() uint64 {
	if b == nil || b.cookies == nil {
		return 0
	}
	return b.cookies.uploads
}

// CookieAtlasByteSize returns the GPU memory held by b's projector cookie atlas texture, or zero for a nil buffer.
func (b *GPULightBuffer) CookieAtlasByteSize() uint64 {
	if b == nil || b.cookies == nil {
		return 0
	}
	return b.cookies.byteSize()
}

// Buffer returns the underlying uniform buffer.
func (b *GPULightBuffer) Buffer() *gpu.Buffer {
	if b == nil {
		return nil
	}
	return b.buf
}

// Layout returns the bind group layout a pipeline lists at [LightGroup].
func (b *GPULightBuffer) Layout() *gpu.BindGroupLayout {
	if b == nil {
		return nil
	}
	return b.layout
}

// BindGroup returns the bind group a render pass sets at [LightGroup].
func (b *GPULightBuffer) BindGroup() *gpu.BindGroup {
	if b == nil {
		return nil
	}
	return b.group
}

// Bind sets the light bind group at [LightGroup] on pass when b is valid.
func (b *GPULightBuffer) Bind(pass *gpu.RenderPass) {
	if !b.Valid() {
		return
	}
	pass.SetBindGroup(LightGroup, b.group)
}

// ByteSize returns the GPU memory held by the light uniform buffer, or zero for a nil buffer.
func (b *GPULightBuffer) ByteSize() uint64 {
	if b == nil || b.buf == nil {
		return 0
	}
	return b.buf.Size()
}

// Close releases the bind group, layout, and uniform buffer now rather than with the owning scope.
// It is nil-safe and safe to call more than once.
func (b *GPULightBuffer) Close() error {
	if b == nil {
		return nil
	}
	err := flushRetiredCookieGroups(&b.retiredGroups)
	if b.group != nil {
		err = errors.Join(err, b.group.Close())
		b.group = nil
	}
	if b.groupScope != nil {
		b.groupScope.Dispose()
		b.groupScope = nil
	}
	if b.layout != nil {
		err = errors.Join(err, b.layout.Close())
		b.layout = nil
	}
	if b.buf != nil {
		err = errors.Join(err, b.buf.Close())
		b.buf = nil
	}
	if b.cookies != nil {
		err = errors.Join(err, b.cookies.close())
		b.cookies = nil
	}
	return err
}

// PBRMaterial holds glTF 2.0 metallic-roughness surface parameters in linear RGB space.
type PBRMaterial struct {
	// BaseColor is linear RGB albedo (dielectric diffuse reflectance or metallic F0 specular tint).
	BaseColor math3d.Vec3
	// Alpha is surface opacity in (0, 1]; zero defaults to 1 (opaque) in [NewPBRDrawUniform].
	Alpha float32
	// Metallic blends between dielectric (0) and conductor (1), clamped to [0, 1].
	Metallic float32
	// Roughness is perceptual roughness in [0, 1] (0 = smooth, 1 = fully rough). Internally clamped
	// to >= 0.045 before squaring to alpha = roughness^2 to prevent GGX singularities.
	Roughness float32
	// Emissive is optional linear RGB self-emission added after direct and ambient lighting.
	Emissive math3d.Vec3
	// Clearcoat is the KHR_materials_clearcoat coating intensity in [0, 1] (0 disables clearcoat).
	Clearcoat float32
	// ClearcoatRoughness is the perceptual roughness of the clearcoat layer in [0, 1].
	ClearcoatRoughness float32
	// Transmission is the KHR_materials_transmission optical transmission factor in [0, 1] (0 disables transmission).
	Transmission float32
	// IOR is the dielectric index of refraction (>= 1.0); zero defaults to 1.5 (F0 = 0.04).
	IOR float32
	// Retroreflection blends the base specular lobe toward retroreflection (KHR_materials_retroreflection) in [0, 1]; zero disables retroreflection.
	Retroreflection float32
	// EnergyCompensation enables Fdez-Agüera / Turquin / Filament multi-scattering GGX energy compensation on the specular lobe (zero value preserves legacy single-scattering evaluation).
	EnergyCompensation bool
	// Rim adds optional per-light Fresnel edge lighting on lit surfaces; a zero Amount disables it.
	Rim RimFeature
	// Backlight adds optional wrapped back-face diffuse lighting in linear RGB; a zero Color disables it.
	Backlight BacklightFeature
	// Anisotropy selects optional anisotropic GGX specular response; a zero Strength disables it.
	Anisotropy AnisotropyFeature
	// specularCut is the SpecularCut of the light EvaluatePBR is evaluated for.
	specularCut float32
	// Tangent optionally supplies the world-space surface tangent for Anisotropy; when zero, EvaluatePBR derives one via [FallbackTangent] and rotates it by Anisotropy.Rotation.
	Tangent math3d.Vec3
	// Sheen adds an optional Charlie sheen layer over the base BRDF; a zero Color disables it.
	Sheen SheenFeature
	// Subsurface adds optional scattered diffuse light; a zero Amount disables it.
	Subsurface SubsurfaceFeature
	// Curvature is how far the unit surface normal turns per scene unit at the shaded point (1/R on a sphere of radius R), which widens a solid Subsurface's wrap as [SubsurfaceWrap] makes it. The CPU references shade one point with no neighbours, so they take it here where the feature shader estimates it from screen-space derivatives. 0 is a flat surface, which does not wrap, and [UnknownCurvature] gives the fixed wrap of an unknown curvature. Only a solid Subsurface reads it.
	Curvature float32
	// DepthLayer shifts clip-space depth in [-MaxDepthLayer, MaxDepthLayer] without altering screen-space XY positions to resolve coplanar multi-material Z-fighting (positive pulls toward the camera, negative pushes away, 0 disables).
	DepthLayer float32
	// NoReceiveShadow skips shadow-map evaluation when true while keeping direct lighting, IBL, and shadow casting independent (zero value receives shadows, #4269).
	NoReceiveShadow bool
	// NoFog skips scene fog attenuation on this material.
	NoFog bool
	// NoToneMap skips tone mapping while preserving sRGB/linear output encoding.
	NoToneMap bool
	// FlatShading computes geometric face normals per fragment via dpdx/dpdy(world_pos).
	FlatShading bool
	// Dithering applies 8-bit output debanding before final quantization.
	Dithering bool
}

// WithVertexColor returns a copy of m with BaseColor multiplied by c.XYZ and Alpha multiplied by
// c.W (treating a zero Alpha on m as 1, matching [NewPBRDrawUniform]), so passing the result to
// [EvaluatePBR], [ShadePoint], [ShadePointShadowed], [ShadePointVisibility], or [EvaluateIBL]
// reproduces a [LitPBRPipelineOptions].VertexColors fragment on the CPU.
func (m PBRMaterial) WithVertexColor(c math3d.Vec4) PBRMaterial {
	alpha := m.Alpha
	if alpha == 0 {
		alpha = 1
	}
	m.BaseColor = math3d.Vec3{
		X: m.BaseColor.X * c.X,
		Y: m.BaseColor.Y * c.Y,
		Z: m.BaseColor.Z * c.Z,
	}
	m.Alpha = clamp01(alpha) * c.W
	return m
}

// PBRDrawUniform holds the per-draw world transform, normal matrix, [PBRMaterial],
// render layer bitmask, screen-door visibility fade, UV transform, and extension parameters matching [LitPBRWGSL].
type PBRDrawUniform struct {
	Model        math3d.Mat4
	NormalMatrix math3d.Mat4
	BaseColor    math3d.Vec4
	PBRParams    math3d.Vec4
	Emissive     math3d.Vec4
	// Layer is the object's 32-bit render layer bitmask tested against each
	// light's LightMask. Zero defaults to [scene3d.LayerDefault] (1).
	Layer uint32
	// Fade is the screen-door dither visibility factor in (0, 1] produced by
	// [VisibilityRange.Evaluate]. Zero (or >= 1) disables dithering so zero-value
	// struct literals render fully opaque.
	Fade float32
	// InvertDither inverts the 4x4 Bayer screen-door threshold test when Fade is
	// in (0, 1) so overlapping LOD meshes with complementary weights (1-t, false)
	// and (t, true) partition every 4x4 pixel cell cleanly with zero holes,
	// encoded in bit 31 (0x80000000) of visibility.y (#4290).
	InvertDither bool
	// AlphaHash enables deterministic screen-space alpha-hashed discard in
	// shaders that read bit 16 (0x10000) of visibility.y, discarding fragments
	// whose base alpha is at or below the pixel's screen-space hash threshold
	// while keeping depth writes enabled on the opaque pipeline.
	AlphaHash bool
	// UVTransform scales and offsets the texture coordinates a shader samples the material's textures at (uv * Scale + Offset), encoded after the visibility block. A zero Scale is {1, 1}, so the zero value is the identity.
	UVTransform UVTransform
	// UVRotation is an optional counter-clockwise UV rotation in radians (glTF KHR_texture_transform order T * R * S) packed into emissive.w alongside the alpha-blend flag without changing PBRDrawUniformSize. Zero leaves emissive.w untouched.
	UVRotation float32
	// ObjectID is a caller-defined stable identifier available to fragment shaders for auxiliary object-ID passes.
	ObjectID uint32
	// Clearcoat is the KHR_materials_clearcoat coating intensity in [0, 1] (0 disables clearcoat), encoded in ext_params.x at byte offset 208.
	Clearcoat float32
	// ClearcoatRoughness is the perceptual roughness of the clearcoat layer in [0, 1], encoded in ext_params.y at byte offset 212.
	ClearcoatRoughness float32
	// Transmission is the KHR_materials_transmission optical transmission factor in [0, 1], encoded in ext_params.z at byte offset 216.
	Transmission float32
	// IOR is the dielectric index of refraction (>= 1.0; zero defaults to [DefaultMaterialIOR] = 1.5), encoded in ext_params.w at byte offset 220.
	IOR float32
	// Triplanar projects material textures along the three object-space axes instead of reading mesh UVs, encoded in bit 17 (0x20000) of visibility.y.
	Triplanar bool
	// NoReceiveShadow skips shadow-map evaluation when true while keeping direct lighting, IBL, and shadow casting independent, encoded in bit 18 (0x40000) of visibility.y (#4269).
	NoReceiveShadow bool
	// DepthLayer shifts clip-space depth in [-MaxDepthLayer, MaxDepthLayer] without altering screen-space XY positions to resolve coplanar multi-material Z-fighting, encoded as IEEE-754 float32 bits in visibility.w at byte offset 188 (0 when disabled).
	DepthLayer float32
	// NoFog skips scene fog attenuation, encoded in bit 19 ([DrawFlagNoFog]) of visibility.y.
	NoFog bool
	// NoToneMap skips tone mapping while preserving sRGB/linear output encoding, encoded in bit 20 ([DrawFlagNoToneMap]) of visibility.y.
	NoToneMap bool
	// FlatShading computes geometric face normals via dpdx/dpdy(world_pos), encoded in bit 21 ([DrawFlagFlatShading]) of visibility.y.
	FlatShading bool
	// Dithering applies 8-bit output debanding, encoded in bit 22 ([DrawFlagDithering]) of visibility.y.
	Dithering bool
	// Retroreflection blends the base specular lobe toward retroreflection (KHR_materials_retroreflection) in [0, 1], encoded in PBRParams.Z (offset by +2 when EnergyCompensation is enabled).
	Retroreflection float32
	// EnergyCompensation enables Filament-style multi-scattering GGX energy compensation, encoded by offsetting PBRParams.Z by +2.
	EnergyCompensation bool
}

// NewPBRDrawUniform constructs a [PBRDrawUniform] from an object-to-world model matrix and a [PBRMaterial],
// deriving the normal matrix via [math3d.NormalMatrix] (falling back to identity if model is singular).
func NewPBRDrawUniform(model math3d.Mat4, mat PBRMaterial) PBRDrawUniform {
	nm4 := math3d.Mat4Identity()
	if nm, ok := math3d.NormalMatrix(model); ok {
		nm4 = math3d.Mat4{
			nm[0], nm[1], nm[2], 0,
			nm[3], nm[4], nm[5], 0,
			nm[6], nm[7], nm[8], 0,
			0, 0, 0, 1,
		}
	}
	alpha := mat.Alpha
	if alpha == 0 {
		alpha = 1
	}
	return PBRDrawUniform{
		Model:              model,
		NormalMatrix:       nm4,
		BaseColor:          math3d.Vec4{X: mat.BaseColor.X, Y: mat.BaseColor.Y, Z: mat.BaseColor.Z, W: clamp01(alpha)},
		PBRParams:          math3d.Vec4{X: clamp01(mat.Metallic), Y: clamp01(mat.Roughness)},
		Emissive:           math3d.Vec4{X: mat.Emissive.X, Y: mat.Emissive.Y, Z: mat.Emissive.Z},
		Layer:              scene3d.LayerDefault,
		Fade:               1,
		Clearcoat:          clamp01(mat.Clearcoat),
		ClearcoatRoughness: clamp01(mat.ClearcoatRoughness),
		Transmission:       clamp01(mat.Transmission),
		IOR:                mat.IOR,
		NoReceiveShadow:    mat.NoReceiveShadow,
		DepthLayer:         ClampDepthLayer(mat.DepthLayer),
		NoFog:              mat.NoFog,
		NoToneMap:          mat.NoToneMap,
		FlatShading:        mat.FlatShading,
		Dithering:          mat.Dithering,
		Retroreflection:    clamp01(finiteOrZero(mat.Retroreflection)),
		EnergyCompensation: mat.EnergyCompensation,
	}
}

// Encode writes u into dst as the little-endian block [LitPBRWGSL] declares and returns
// dst[:PBRDrawUniformSize] without allocating. It panics if len(dst) < PBRDrawUniformSize.
func (u *PBRDrawUniform) Encode(dst []byte) []byte {
	if len(dst) < PBRDrawUniformSize {
		panic("render3d: PBRDrawUniform.Encode: dst shorter than PBRDrawUniformSize")
	}
	dst = dst[:PBRDrawUniformSize]
	_ = dst[PBRDrawUniformSize-1]
	putMat4(dst[0:64], &u.Model)
	putMat4(dst[64:128], &u.NormalMatrix)
	binary.LittleEndian.PutUint32(dst[128:132], math.Float32bits(u.BaseColor.X))
	binary.LittleEndian.PutUint32(dst[132:136], math.Float32bits(u.BaseColor.Y))
	binary.LittleEndian.PutUint32(dst[136:140], math.Float32bits(u.BaseColor.Z))
	binary.LittleEndian.PutUint32(dst[140:144], math.Float32bits(u.BaseColor.W))
	pbrParams := u.PBRParams
	retro := clamp01(finiteOrZero(u.Retroreflection))
	if u.EnergyCompensation {
		pbrParams.Z = 2 + retro
	} else if retro > 0 {
		pbrParams.Z = retro
	}
	binary.LittleEndian.PutUint32(dst[144:148], math.Float32bits(pbrParams.X))
	binary.LittleEndian.PutUint32(dst[148:152], math.Float32bits(pbrParams.Y))
	binary.LittleEndian.PutUint32(dst[152:156], math.Float32bits(pbrParams.Z))
	binary.LittleEndian.PutUint32(dst[156:160], math.Float32bits(pbrParams.W))
	emissiveW := u.Emissive.W
	if u.UVRotation != 0 {
		if rot := wrapUVRotation(u.UVRotation); rot != 0 {
			if emissiveW > 0.5 {
				emissiveW = 1 + rot
			} else {
				emissiveW = -rot
			}
		}
	}
	binary.LittleEndian.PutUint32(dst[160:164], math.Float32bits(u.Emissive.X))
	binary.LittleEndian.PutUint32(dst[164:168], math.Float32bits(u.Emissive.Y))
	binary.LittleEndian.PutUint32(dst[168:172], math.Float32bits(u.Emissive.Z))
	binary.LittleEndian.PutUint32(dst[172:176], math.Float32bits(emissiveW))
	layer := u.Layer
	if layer == 0 {
		layer = scene3d.LayerDefault
	}
	binary.LittleEndian.PutUint32(dst[176:180], layer)
	var visY uint32
	if u.Fade > 0 && u.Fade < 1 {
		visY = encodeVisibilityDither(u.Fade, u.InvertDither)
	}
	if u.AlphaHash {
		visY |= 1 << 16
	}
	if u.Triplanar {
		visY |= 1 << 17
	}
	if u.NoReceiveShadow {
		visY |= VisibilityNoReceiveShadowBit
	}
	if u.NoFog {
		visY |= DrawFlagNoFog
	}
	if u.NoToneMap {
		visY |= DrawFlagNoToneMap
	}
	if u.FlatShading {
		visY |= DrawFlagFlatShading
	}
	if u.Dithering {
		visY |= DrawFlagDithering
	}
	binary.LittleEndian.PutUint32(dst[180:184], visY)
	binary.LittleEndian.PutUint32(dst[184:188], u.ObjectID)
	if u.DepthLayer == 0 {
		binary.LittleEndian.PutUint32(dst[188:192], 0)
	} else {
		binary.LittleEndian.PutUint32(dst[188:192], math.Float32bits(ClampDepthLayer(u.DepthLayer)))
	}
	if u.UVTransform == (UVTransform{}) {
		const oneBits = 0x3f800000
		binary.LittleEndian.PutUint32(dst[192:196], oneBits)
		binary.LittleEndian.PutUint32(dst[196:200], oneBits)
		binary.LittleEndian.PutUint32(dst[200:204], 0)
		binary.LittleEndian.PutUint32(dst[204:208], 0)
	} else {
		uvt := u.UVTransform.Normalized()
		binary.LittleEndian.PutUint32(dst[192:196], math.Float32bits(uvt.Scale[0]))
		binary.LittleEndian.PutUint32(dst[196:200], math.Float32bits(uvt.Scale[1]))
		binary.LittleEndian.PutUint32(dst[200:204], math.Float32bits(uvt.Offset[0]))
		binary.LittleEndian.PutUint32(dst[204:208], math.Float32bits(uvt.Offset[1]))
	}
	ior := u.IOR
	if !finite(ior) || ior < 1 {
		ior = DefaultMaterialIOR
	}
	binary.LittleEndian.PutUint32(dst[208:212], math.Float32bits(clamp01(u.Clearcoat)))
	binary.LittleEndian.PutUint32(dst[212:216], math.Float32bits(clamp01(u.ClearcoatRoughness)))
	binary.LittleEndian.PutUint32(dst[216:220], math.Float32bits(clamp01(u.Transmission)))
	binary.LittleEndian.PutUint32(dst[220:224], math.Float32bits(ior))
	return dst
}

// wrapUVRotation normalizes a finite UV rotation angle in radians into [0, 2*pi),
// returning 0 for non-finite values and angles equivalent to 0 mod 2*pi so the
// packed emissive.w encoding stays strictly distinct from the 0.5 alpha-blend threshold.
func wrapUVRotation(rad float32) float32 {
	r64 := float64(rad)
	if math.IsNaN(r64) || math.IsInf(r64, 0) || r64 == 0 {
		return 0
	}
	const twoPi = 2 * math.Pi
	r64 = math.Mod(r64, twoPi)
	if r64 < 0 {
		r64 += twoPi
	}
	r := float32(r64)
	if r <= 0 || r >= float32(twoPi) {
		return 0
	}
	return r
}

// PBRDrawBuffer holds a [PBRDrawUniform] buffer and bind group bound at [PBRDrawGroup] for [LitPBRWGSL].
type PBRDrawBuffer struct {
	dev         *gpu.Device
	buf         *gpu.Buffer
	layout      *gpu.BindGroupLayout
	ownedLayout bool
	group       *gpu.BindGroup
	scratch     [PBRDrawUniformSize]byte
}

// NewPBRDrawBuffer creates a per-draw PBR uniform buffer, bind group layout (or reuses sharedLayout if
// non-nil), and bind group on dev, scoped to cx.
func NewPBRDrawBuffer(cx *core.Scope, dev *gpu.Device, sharedLayout *gpu.BindGroupLayout, initial PBRDrawUniform, retained bool) (*PBRDrawBuffer, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	b := &PBRDrawBuffer{dev: dev}
	initial.Encode(b.scratch[:])
	buf, err := dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    "render3d.pbr_draw",
		Size:     PBRDrawUniformSize,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Data:     b.scratch[:],
		Retained: retained,
	})
	if err != nil {
		return nil, err
	}
	layout := sharedLayout
	ownedLayout := false
	if layout == nil {
		layout, err = dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
			Label: "render3d.pbr_draw",
			Entries: []gpu.BindGroupLayoutEntry{{
				Binding:    0,
				Visibility: gpu.StageVertex | gpu.StageFragment,
				Type:       gpu.BindingUniform,
			}},
		})
		if err != nil {
			_ = buf.Close()
			return nil, err
		}
		ownedLayout = true
	}
	group, err := dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
		Label:   "render3d.pbr_draw",
		Layout:  layout,
		Entries: []gpu.BindGroupEntry{{Binding: 0, Buffer: buf, Size: PBRDrawUniformSize}},
	})
	if err != nil {
		if ownedLayout {
			_ = layout.Close()
		}
		_ = buf.Close()
		return nil, err
	}
	b.buf = buf
	b.layout = layout
	b.ownedLayout = ownedLayout
	b.group = group
	return b, nil
}

// Write uploads u into the draw uniform buffer. Pass the current *gpu.Device or nil to reuse the stored one.
func (b *PBRDrawBuffer) Write(dev *gpu.Device, u PBRDrawUniform) {
	if b == nil || !b.buf.Valid() {
		return
	}
	target := dev
	if target == nil {
		target = b.dev
	} else {
		b.dev = dev
	}
	if target == nil {
		return
	}
	target.WriteBuffer(b.buf, 0, u.Encode(b.scratch[:]))
}

// Layout returns the bind group layout for [PBRDrawGroup].
func (b *PBRDrawBuffer) Layout() *gpu.BindGroupLayout { return b.layout }

// BindGroup returns the bind group to bind at [PBRDrawGroup].
func (b *PBRDrawBuffer) BindGroup() *gpu.BindGroup { return b.group }

// Valid reports whether the draw buffer and bind group are live.
func (b *PBRDrawBuffer) Valid() bool {
	return b != nil && b.buf.Valid() && b.group.Valid()
}

// Close releases the draw buffer's bind group, uniform buffer, and owned bind group layout (if created
// without a shared layout). It is nil-safe and safe to call more than once.
func (b *PBRDrawBuffer) Close() error {
	if b == nil {
		return nil
	}
	var err error
	if b.group != nil {
		err = errors.Join(err, b.group.Close())
	}
	if b.ownedLayout && b.layout != nil {
		err = errors.Join(err, b.layout.Close())
	}
	if b.buf != nil {
		err = errors.Join(err, b.buf.Close())
	}
	return err
}

// NewLitPBRPipeline compiles [LitPBRWGSL] and creates a back-face-culled triangle-list pipeline configured
// for [MeshVertexLayout] with bind groups [CameraGroup], [LightGroup], and [PBRDrawGroup].
// Pass depthFormat = [gpu.FormatUndefined] when rendering without a depth attachment.
func NewLitPBRPipeline(cx *core.Scope, dev *gpu.Device, camLayout, lightLayout, drawLayout *gpu.BindGroupLayout, depthFormat gpu.TextureFormat) (*gpu.Pipeline, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	layouts := make([]*gpu.BindGroupLayout, PBRDrawGroup+1)
	layouts[CameraGroup] = camLayout
	layouts[LightGroup] = lightLayout
	layouts[PBRDrawGroup] = drawLayout
	return newLitPBRPipeline(cx, dev, "render3d.lit_pbr", LitPBRWGSL, layouts, MeshVertexLayout(), dev.SurfaceFormat(), depthFormat, 1)
}

// litPBRLinearWGSL is [LitPBRWGSL] writing the lit linear color without sRGB encoding, compiled by [NewLitPBRPipelineWithOptions] when [LitPBRPipelineOptions].LinearOutput is set.
const litPBRLinearWGSL = litPBRPreludeWGSL + litPBRFragmentHeadWGSL + `	return vec4<f32>(lit, pbr_draw.base_color.a);
}
`

// LitPBRPipelineOptions configures [NewLitPBRPipelineWithOptions].
type LitPBRPipelineOptions struct {
	// Label names the pipeline in GPU capture tools; empty picks render3d.lit_pbr, lit_pbr_fog, lit_pbr_ibl, lit_pbr_shadow, lit_pbr_spot_shadow or lit_pbr_point_shadow with a .linear suffix for LinearOutput.
	Label string
	// ColorFormat sets the color attachment format; [gpu.FormatUndefined] defaults to dev.SurfaceFormat(). Use [HDRTarget.Format] when drawing into an [HDRTarget].
	ColorFormat gpu.TextureFormat
	// DepthFormat enables depth testing and writes when not [gpu.FormatUndefined].
	DepthFormat gpu.TextureFormat
	// FogLayout, when set, compiles [LitPBRFogWGSL] with this layout ([GPUFogBuffer.Layout]) at [FogGroup], as [NewLitPBRFogPipeline] does.
	FogLayout *gpu.BindGroupLayout
	// IBLLayout, when set, compiles [LitPBRIBLWGSL] with this layout ([GPUIBLBuffer.Layout]) at [IBLGroup], as [NewLitPBRIBLPipeline] does. Fog and IBL share bind group 3, so setting both is an error.
	IBLLayout *gpu.BindGroupLayout
	// SkinLayout, when set, compiles [LitPBRSkinnedWGSL] with this layout ([GPUSkinPalette.Layout]) at [LitPBRSkinGroup] and takes [SkinnedVertexLayout] vertices, so a [GPUSkinnedMesh] is drawn with scene lights. The vertex stage skins each vertex with the palette and then applies the per-draw model and normal matrices: use an identity model with [SkinJointMatrices] (world-space joints), or the mesh node's world matrix with mesh-local joints such as anim3d's Player.SkinMatricesForNode. Fog, IBL and skinning all use bind group 3, so SkinLayout cannot be combined with FogLayout or IBLLayout.
	SkinLayout *gpu.BindGroupLayout
	// ShadowLayout, when set, compiles [LitPBRShadowWGSL] with this layout ([DirectionalShadowMap.Layout]) at [ShadowGroup], as [NewLitPBRShadowPipeline] does, so the first directional light is attenuated by the shadow map. The shadow uses bind group 3 like fog, IBL and skinning, so ShadowLayout cannot be combined with FogLayout, IBLLayout or SkinLayout.
	ShadowLayout *gpu.BindGroupLayout
	// SpotShadowLayout, when set, compiles [LitPBRSpotShadowWGSL] with this layout ([SpotShadowMap.Layout]) at [LocalShadowGroup], as [NewLitPBRSpotShadowPipeline] does, so the first spot light of the [LightRig] is attenuated by the spot shadow map. It uses bind group 3 like the directional shadow, fog, IBL and skinning, so it cannot be combined with any of them.
	SpotShadowLayout *gpu.BindGroupLayout
	// SpotShadowAtlasLayout, when set, compiles [LitPBRSpotShadowAtlasWGSL] with this layout ([SpotShadowAtlas.Layout]) at [LocalShadowGroup], as [NewLitPBRSpotShadowAtlasPipeline] does, so up to [MaxShadowedSpotLights] spot lights of the [LightRig] are attenuated by the spot shadow atlas. It uses bind group 3 like the single spot shadow, point shadow, directional shadow, CSM, fog, IBL and skinning, so it cannot be combined with any of them.
	SpotShadowAtlasLayout *gpu.BindGroupLayout
	// PointShadowLayout, when set, compiles [LitPBRPointShadowWGSL] with this layout ([PointShadowMap.Layout]) at [LocalShadowGroup], as [NewLitPBRPointShadowPipeline] does, so the first point light of the [LightRig] is attenuated by the point shadow atlas. It uses bind group 3 like the directional shadow, fog, IBL and skinning, so it cannot be combined with any of them.
	PointShadowLayout *gpu.BindGroupLayout
	// PointShadowAtlasLayout, when set, compiles [LitPBRPointShadowAtlasWGSL] with this layout ([PointShadowAtlas.Layout]) at [LocalShadowGroup], as [NewLitPBRPointShadowAtlasPipeline] does, so up to [MaxShadowedPointLights] point lights of the [LightRig] are attenuated by the point shadow atlas.
	PointShadowAtlasLayout *gpu.BindGroupLayout
	// VSMShadowLayout, when set, compiles [LitPBRVSMShadowWGSL] with this layout ([VSMShadowMap.Layout]) at [ShadowGroup], as [NewLitPBRVSMShadowPipeline] does, so the first directional light is attenuated by the variance shadow map.
	VSMShadowLayout *gpu.BindGroupLayout
	// CSMLayout, when set, compiles [LitPBRCSMWGSL] with this layout ([CascadedShadowMap.Layout]) at [CSMGroup], as [NewLitPBRCSMPipeline] does, so the first directional light of the [LightRig] is attenuated by the cascaded shadow map. It uses bind group 3 like the single directional shadow, spot and point shadows, fog, IBL and skinning, so it cannot be combined with any of them.
	CSMLayout *gpu.BindGroupLayout
	// VertexColors selects [ColoredVertexLayout] (stride 48 bytes, @location(3) linear RGBA color for glTF COLOR_0) and multiplies pbr_draw.base_color (both RGB and alpha) by the linear vertex color before shading (and before IBL evaluation when IBLLayout is set), so a [GPUColoredMesh] can be drawn with scene lights. Cannot be combined with SkinLayout because [SkinnedVertexLayout] has no vertex color attribute.
	VertexColors bool
	// LinearOutput skips the final linear-to-sRGB encoding and its clamp to [0, 1] and writes the lit linear radiance ([ShadePoint], plus [EvaluateIBL] or [Fog.Apply] when enabled), for drawing into an [HDRTarget] that a [ToneMapPass] then resolves to the display.
	LinearOutput bool
	// SampleCount is the MSAA sample count of the render pass the pipeline draws into, such as an [HDRTarget] or [MSAATarget] created with SampleCount 4; it is resolved with [ClampSampleCount], so 0 and 1 draw single-sampled and 2 or more draw 4x on a device with [gpu.Features].MSAA4x (#3687).
	SampleCount int
	// ReversedZ selects [gpu.CompareGreater] depth comparison for reversed [1, 0] NDC depth buffers.
	ReversedZ bool
	// ClipPlanesLayout, when set, binds a [GPUClipPlanes] layout at bind group 3 (exclusive with other group-3 layouts) and discards world-space clipped fragments. Zero overhead when nil.
	ClipPlanesLayout *gpu.BindGroupLayout
	// RenderState optionally overrides color write mask, blending, depth compare/write, hardware depth bias, and stencil state.
	RenderState PipelineRenderState
}

// NewLitPBRPipelineWithOptions creates a lit PBR pipeline like [NewLitPBRPipeline], [NewLitPBRFogPipeline], [NewLitPBRIBLPipeline], [NewLitPBRShadowPipeline], [NewLitPBRSpotShadowPipeline], [NewLitPBRPointShadowPipeline] or [NewLitPBRCSMPipeline], with a configurable color format, with [LitPBRPipelineOptions].VertexColors linear vertex colors, with [LitPBRPipelineOptions].LinearOutput linear HDR output for an [HDRTarget], and with [LitPBRPipelineOptions].SkinLayout GPU skinning.
func NewLitPBRPipelineWithOptions(cx *core.Scope, dev *gpu.Device, camLayout, lightLayout, drawLayout *gpu.BindGroupLayout, opts LitPBRPipelineOptions) (*gpu.Pipeline, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if err := opts.RenderState.Validate(); err != nil {
		return nil, err
	}
	if opts.VertexColors && opts.SkinLayout != nil {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: VertexColors uses ColoredVertexLayout and cannot be combined with SkinLayout"}
	}
	if opts.FogLayout != nil && opts.IBLLayout != nil {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: fog and IBL both use bind group 3; set FogLayout or IBLLayout, not both"}
	}
	if opts.SkinLayout != nil && (opts.FogLayout != nil || opts.IBLLayout != nil) {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: skinning shares bind group 3 with fog and IBL; set SkinLayout without FogLayout or IBLLayout"}
	}
	if opts.ShadowLayout != nil && (opts.FogLayout != nil || opts.IBLLayout != nil || opts.SkinLayout != nil) {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: the directional shadow shares bind group 3 with fog, IBL and skinning; set ShadowLayout without FogLayout, IBLLayout or SkinLayout"}
	}
	if opts.SpotShadowLayout != nil || opts.SpotShadowAtlasLayout != nil || opts.PointShadowLayout != nil || opts.PointShadowAtlasLayout != nil || opts.VSMShadowLayout != nil {
		group3 := 0
		for _, l := range [...]*gpu.BindGroupLayout{opts.FogLayout, opts.IBLLayout, opts.SkinLayout, opts.ShadowLayout, opts.SpotShadowLayout, opts.SpotShadowAtlasLayout, opts.PointShadowLayout, opts.PointShadowAtlasLayout, opts.VSMShadowLayout} {
			if l != nil {
				group3++
			}
		}
		if group3 > 1 {
			return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: spot, point and VSM shadows use bind group 3 like the directional shadow, fog, IBL and skinning; set at most one of them"}
		}
	}
	if opts.CSMLayout != nil {
		for _, l := range [...]*gpu.BindGroupLayout{opts.FogLayout, opts.IBLLayout, opts.SkinLayout, opts.ShadowLayout, opts.SpotShadowLayout, opts.SpotShadowAtlasLayout, opts.PointShadowLayout, opts.PointShadowAtlasLayout, opts.VSMShadowLayout} {
			if l != nil {
				return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: the cascaded shadow map uses bind group 3 like the directional, spot, point and VSM shadows, fog, IBL and skinning; set CSMLayout without any of them"}
			}
		}
	}
	if opts.ClipPlanesLayout != nil {
		if !opts.ClipPlanesLayout.Valid() {
			return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid clip planes bind group layout"}
		}
		for _, l := range [...]*gpu.BindGroupLayout{opts.FogLayout, opts.IBLLayout, opts.SkinLayout, opts.ShadowLayout, opts.SpotShadowLayout, opts.SpotShadowAtlasLayout, opts.PointShadowLayout, opts.CSMLayout} {
			if l != nil {
				return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: clip planes share bind group 3 with shadows, fog, IBL and skinning; set ClipPlanesLayout without any of them"}
			}
		}
	}
	label, src, linearSrc := "render3d.lit_pbr", LitPBRWGSL, litPBRLinearWGSL
	vertexLayout := MeshVertexLayout()
	layouts := make([]*gpu.BindGroupLayout, PBRDrawGroup+1, FogGroup+1)
	switch {
	case opts.SkinLayout != nil:
		if !opts.SkinLayout.Valid() {
			return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid skin bind group layout"}
		}
		label, src, linearSrc = "render3d.lit_pbr_skinned", LitPBRSkinnedWGSL, litPBRSkinnedLinearWGSL
		vertexLayout = SkinnedVertexLayout()
		layouts = append(layouts, opts.SkinLayout)
	case opts.FogLayout != nil:
		label, src, linearSrc = "render3d.lit_pbr_fog", LitPBRFogWGSL, litPBRFogLinearWGSL
		layouts = append(layouts, opts.FogLayout)
	case opts.IBLLayout != nil:
		label, src, linearSrc = "render3d.lit_pbr_ibl", LitPBRIBLWGSL, litPBRIBLLinearWGSL
		layouts = append(layouts, opts.IBLLayout)
	case opts.ShadowLayout != nil:
		label, src, linearSrc = "render3d.lit_pbr_shadow", LitPBRShadowWGSL, litPBRShadowLinearWGSL
		layouts = append(layouts, opts.ShadowLayout)
	case opts.SpotShadowLayout != nil:
		label, src, linearSrc = "render3d.lit_pbr_spot_shadow", LitPBRSpotShadowWGSL, litPBRSpotShadowLinearWGSL
		layouts = append(layouts, opts.SpotShadowLayout)
	case opts.SpotShadowAtlasLayout != nil:
		label, src, linearSrc = "render3d.lit_pbr_spot_shadow_atlas", LitPBRSpotShadowAtlasWGSL, litPBRSpotShadowAtlasLinearWGSL
		layouts = append(layouts, opts.SpotShadowAtlasLayout)
	case opts.PointShadowLayout != nil:
		label, src, linearSrc = "render3d.lit_pbr_point_shadow", LitPBRPointShadowWGSL, litPBRPointShadowLinearWGSL
		layouts = append(layouts, opts.PointShadowLayout)
	case opts.PointShadowAtlasLayout != nil:
		label, src, linearSrc = "render3d.lit_pbr_point_shadow_atlas", LitPBRPointShadowAtlasWGSL, litPBRPointShadowAtlasLinearWGSL
		layouts = append(layouts, opts.PointShadowAtlasLayout)
	case opts.VSMShadowLayout != nil:
		label, src, linearSrc = "render3d.lit_pbr_vsm_shadow", LitPBRVSMShadowWGSL, litPBRVSMShadowLinearWGSL
		layouts = append(layouts, opts.VSMShadowLayout)
	case opts.CSMLayout != nil:
		label, src, linearSrc = "render3d.lit_pbr_csm", LitPBRCSMWGSL, litPBRCSMLinearWGSL
		layouts = append(layouts, opts.CSMLayout)
	}
	layouts[CameraGroup] = camLayout
	layouts[LightGroup] = lightLayout
	layouts[PBRDrawGroup] = drawLayout
	if opts.VertexColors {
		src = litPBRWithVertexColors(src)
		linearSrc = litPBRWithVertexColors(linearSrc)
		vertexLayout = ColoredVertexLayout()
		label += ".colored"
	}
	if opts.LinearOutput {
		src = linearSrc
		label += ".linear"
	}
	if opts.ClipPlanesLayout != nil {
		clipped, err := litPBRWithClipPlanes(src, uint32(len(layouts)))
		if err != nil {
			return nil, err
		}
		src = clipped
		layouts = append(layouts, opts.ClipPlanesLayout)
		label += ".clip"
	}
	if opts.Label != "" {
		label = opts.Label
	}
	colorFmt := opts.ColorFormat
	if colorFmt == gpu.FormatUndefined {
		colorFmt = dev.SurfaceFormat()
	}
	return newLitPBRPipelineWithState(cx, dev, label, src, layouts, vertexLayout, colorFmt, opts.DepthFormat, ClampSampleCount(dev, opts.SampleCount), opts.ReversedZ, opts.RenderState)
}

// newLitPBRPipeline compiles src and creates the back-face-culled triangle-list pipeline [NewLitPBRPipeline] and [NewLitPBRFogPipeline] share.
func newLitPBRPipeline(cx *core.Scope, dev *gpu.Device, label, src string, layouts []*gpu.BindGroupLayout, vertexLayout gpu.VertexBufferLayout, colorFormat, depthFormat gpu.TextureFormat, sampleCount int) (*gpu.Pipeline, error) {
	return newLitPBRPipelineWithState(cx, dev, label, src, layouts, vertexLayout, colorFormat, depthFormat, sampleCount, false, PipelineRenderState{})
}

func newLitPBRPipelineWithState(cx *core.Scope, dev *gpu.Device, label, src string, layouts []*gpu.BindGroupLayout, vertexLayout gpu.VertexBufferLayout, colorFormat, depthFormat gpu.TextureFormat, sampleCount int, reversedZ bool, state PipelineRenderState) (*gpu.Pipeline, error) {
	mod, err := compileCachedWGSL(src)
	if err != nil {
		return nil, err
	}
	target := gpu.ColorTargetState{Format: colorFormat, WriteMask: gpu.ColorWriteAll}
	state.ApplyToTarget(&target)
	desc := gpu.PipelineDesc{
		Label:         label,
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Layouts:       layouts,
		VertexBuffers: []gpu.VertexBufferLayout{vertexLayout},
		Primitive: gpu.PrimitiveState{
			Topology:  gpu.TopologyTriangleList,
			FrontFace: gpu.FrontCCW,
			CullMode:  gpu.CullBack,
		},
		Targets:     []gpu.ColorTargetState{target},
		SampleCount: sampleCount,
	}
	if depthFormat != gpu.FormatUndefined {
		desc.DepthStencil = DepthStencilState(depthFormat, true, reversedZ)
		state.ApplyToDepthStencil(desc.DepthStencil)
	}
	return dev.CreatePipeline(cx, desc)
}

// PointLightAttenuation computes the glTF KHR_lights_punctual inverse-square distance attenuation with
// smooth range windowing:
//
//	max(min(1 - (d / lightRange)^4, 1), 0)^2 / max(distSq, 1e-4)
//
// When lightRange <= 0, pure clamped inverse-square attenuation 1 / max(distSq, 1e-4) is returned.
// This matches point_light_attenuation in [LightWGSL].
func PointLightAttenuation(distSq, lightRange float32) float32 {
	if distSq < 0 {
		distSq = 0
	}
	invD2 := float32(1.0) / max(distSq, minPointLightDistSq)
	if lightRange > 0 {
		ratio := float32(math.Sqrt(float64(distSq))) / lightRange
		ratio2 := ratio * ratio
		window := clamp01(1 - ratio2*ratio2)
		return invD2 * window * window
	}
	return invD2
}

// EvaluatePBR evaluates the glTF 2.0 metallic-roughness Cook-Torrance GGX BRDF (diffuse + specular,
// before multiplying by light radiance and NdotL) for unit surface normal n, unit view direction v
// toward the eye, and unit light direction l toward the light.
//
// It uses dielectric F0 = 0.04, Schlick Fresnel, Trowbridge-Reitz GGX normal distribution,
// height-correlated Smith-GGX visibility, and energy-conserving Lambertian diffuse, matching
// pbr_brdf in [LightWGSL].
//
// Only a light below the surface (n·l <= 0) yields zero. A normal facing away from v, as a normal map's far slope or an interpolated normal at a silhouette can, shades with n·v clamped to 1e-4 instead of losing all direct light.
func EvaluatePBR(n, v, l math3d.Vec3, mat PBRMaterial) math3d.Vec3 {
	ndotl := n.Dot(l)
	if ndotl <= 0 {
		return math3d.Vec3Zero()
	}
	ndotvRaw := n.Dot(v)
	ndotv := max(ndotvRaw, float32(1e-4))
	m := clamp01(mat.Metallic)
	r := clampRange(mat.Roughness, minPerceptualRoughness, 1)
	a := r * r
	a2 := a * a
	const pi = float32(3.14159265)

	f0d := dielectricF0FromIOR(mat.IOR)
	f0 := math3d.Vec3{
		X: f0d + (mat.BaseColor.X-f0d)*m,
		Y: f0d + (mat.BaseColor.Y-f0d)*m,
		Z: f0d + (mat.BaseColor.Z-f0d)*m,
	}
	tr := clamp01(mat.Transmission)
	cc := clamp01(mat.Clearcoat)

	var rim math3d.Vec3
	if rimA := sanitizeUnit(mat.Rim.Amount); rimA > 0 {
		rimTint := sanitizeUnit(mat.Rim.Tint)
		rimT := clamp01(1 - clamp01(ndotvRaw))
		rimFresnel := rimT * rimT * rimT
		rimScale := rimA * rimFresnel / pi
		rim = math3d.Vec3{
			X: (1 + (mat.BaseColor.X-1)*rimTint) * rimScale,
			Y: (1 + (mat.BaseColor.Y-1)*rimTint) * rimScale,
			Z: (1 + (mat.BaseColor.Z-1)*rimTint) * rimScale,
		}
	}

	hRaw := v.Add(l)
	hLen2 := hRaw.LenSq()
	if hLen2 <= 1e-8 {
		invPi := (1 - m) * (1 - tr) / pi
		base := math3d.Vec3{
			X: (1-f0.X)*mat.BaseColor.X*invPi + rim.X,
			Y: (1-f0.Y)*mat.BaseColor.Y*invPi + rim.Y,
			Z: (1-f0.Z)*mat.BaseColor.Z*invPi + rim.Z,
		}
		if cc > 0 {
			fCCView := float32(dielectricF0) + (1-dielectricF0)*pow5F32(1-ndotv)
			base = base.Scale(1 - cc*fCCView)
		}
		return base
	}
	h := hRaw.Scale(float32(1.0 / math.Sqrt(float64(hLen2))))
	ndoth := max(n.Dot(h), float32(0))
	vdoth := max(v.Dot(h), float32(0))

	var d, vis float32
	anisoS := sanitizeAnisoStrength(mat.Anisotropy.Strength)
	if anisoS != 0 {
		at, ab := anisotropyAlphas(mat.Roughness, anisoS)
		tVec := AnisotropyTangent(n, mat.Tangent, mat.Anisotropy.Rotation)
		bVec := n.Cross(tVec)
		tdoth := tVec.Dot(h)
		bdoth := bVec.Dot(h)
		a2Aniso := at * ab
		fx := ab * tdoth
		fy := at * bdoth
		fz := a2Aniso * ndoth
		fDot := max(fx*fx+fy*fy+fz*fz, float32(1e-12))
		w2 := a2Aniso / fDot
		d = a2Aniso * w2 * w2 / pi

		tdotv := tVec.Dot(v)
		bdotv := bVec.Dot(v)
		tdotl := tVec.Dot(l)
		bdotl := bVec.Dot(l)
		gv := ndotl * float32(math.Sqrt(float64(at*tdotv*at*tdotv+ab*bdotv*ab*bdotv+ndotv*ndotv)))
		gl := ndotv * float32(math.Sqrt(float64(at*tdotl*at*tdotl+ab*bdotl*ab*bdotl+ndotl*ndotl)))
		vis = float32(0.5) / max(gv+gl, float32(1e-6))
	} else {
		denom := ndoth*ndoth*(a2-1) + 1
		d = a2 / (pi * denom * denom)

		gv := ndotl * float32(math.Sqrt(float64(ndotv*ndotv*(1-a2)+a2)))
		gl := ndotv * float32(math.Sqrt(float64(ndotl*ndotl*(1-a2)+a2)))
		vis = float32(0.5) / max(gv+gl, float32(1e-6))
	}

	t := clamp01(1 - vdoth)
	t2 := t * t
	t5 := t2 * t2 * t
	f := math3d.Vec3{
		X: f0.X + (1-f0.X)*t5,
		Y: f0.Y + (1-f0.Y)*t5,
		Z: f0.Z + (1-f0.Z)*t5,
	}

	dv := d * vis
	spec := math3d.Vec3{X: dv * f.X, Y: dv * f.Y, Z: dv * f.Z}

	if retro := clamp01(finiteOrZero(mat.Retroreflection)); retro > 0 {
		rView := n.Scale(2 * n.Dot(v)).Sub(v)
		hRetroRaw := rView.Add(l)
		var specRetro math3d.Vec3
		if hrLen2 := hRetroRaw.LenSq(); hrLen2 > 1e-8 {
			hRetro := hRetroRaw.Scale(float32(1.0 / math.Sqrt(float64(hrLen2))))
			ndothR := max(n.Dot(hRetro), float32(0))
			ldothR := max(l.Dot(hRetro), float32(0))
			var dR, visR float32
			if anisoS != 0 {
				at, ab := anisotropyAlphas(mat.Roughness, anisoS)
				tVec := AnisotropyTangent(n, mat.Tangent, mat.Anisotropy.Rotation)
				bVec := n.Cross(tVec)
				tdothR := tVec.Dot(hRetro)
				bdothR := bVec.Dot(hRetro)
				a2Aniso := at * ab
				fx := ab * tdothR
				fy := at * bdothR
				fz := a2Aniso * ndothR
				fDot := max(fx*fx+fy*fy+fz*fz, float32(1e-12))
				w2 := a2Aniso / fDot
				dR = a2Aniso * w2 * w2 / pi

				tdotvR := tVec.Dot(rView)
				bdotvR := bVec.Dot(rView)
				tdotl := tVec.Dot(l)
				bdotl := bVec.Dot(l)
				gvR := ndotl * float32(math.Sqrt(float64(at*tdotvR*at*tdotvR+ab*bdotvR*ab*bdotvR+ndotv*ndotv)))
				glR := ndotv * float32(math.Sqrt(float64(at*tdotl*at*tdotl+ab*bdotl*ab*bdotl+ndotl*ndotl)))
				visR = float32(0.5) / max(gvR+glR, float32(1e-6))
			} else {
				denomR := ndothR*ndothR*(a2-1) + 1
				dR = a2 / (pi * denomR * denomR)
				gvR := ndotl * float32(math.Sqrt(float64(ndotv*ndotv*(1-a2)+a2)))
				glR := ndotv * float32(math.Sqrt(float64(ndotl*ndotl*(1-a2)+a2)))
				visR = float32(0.5) / max(gvR+glR, float32(1e-6))
			}
			tR := clamp01(1 - ldothR)
			tR2 := tR * tR
			tR5 := tR2 * tR2 * tR
			dvR := dR * visR
			specRetro = math3d.Vec3{
				X: dvR * (f0.X + (1-f0.X)*tR5),
				Y: dvR * (f0.Y + (1-f0.Y)*tR5),
				Z: dvR * (f0.Z + (1-f0.Z)*tR5),
			}
		}
		spec = math3d.Vec3{
			X: spec.X + (specRetro.X-spec.X)*retro,
			Y: spec.Y + (specRetro.Y-spec.Y)*retro,
			Z: spec.Z + (specRetro.Z-spec.Z)*retro,
		}
	}
	if mat.EnergyCompensation {
		dfg := DFGMultiscatterApprox(r, ndotv)
		comp := EnergyCompensation(f0, dfg[1])
		spec = math3d.Vec3{
			X: spec.X * comp.X,
			Y: spec.Y * comp.Y,
			Z: spec.Z * comp.Z,
		}
	}

	if mat.specularCut > 0 {
		spec = spec.Scale(1 - mat.specularCut)
	}

	invPi := (1 - m) * (1 - tr) / pi
	if ssA := sanitizeUnit(mat.Subsurface.Amount); ssA > 0 {
		invPi *= 1 - ssA
	}
	res := math3d.Vec3{
		X: (1-f.X)*mat.BaseColor.X*invPi + spec.X,
		Y: (1-f.Y)*mat.BaseColor.Y*invPi + spec.Y,
		Z: (1-f.Z)*mat.BaseColor.Z*invPi + spec.Z,
	}
	if sheenActive(mat.Sheen) {
		sr := sanitizeUnit(mat.Sheen.Roughness)
		scale := 1 - sheenMax(mat.Sheen)*max(sheenAlbedo(ndotv, sr), sheenAlbedo(ndotl, sr))
		lobe := sheenCharlie(ndoth, ndotv, ndotl, sr)
		res = math3d.Vec3{
			X: res.X*scale + sanitizeNonNegativeFinite(mat.Sheen.Color[0])*lobe,
			Y: res.Y*scale + sanitizeNonNegativeFinite(mat.Sheen.Color[1])*lobe,
			Z: res.Z*scale + sanitizeNonNegativeFinite(mat.Sheen.Color[2])*lobe,
		}
	}
	res = res.Add(rim)
	if cc > 0 {
		ccR := clampRange(mat.ClearcoatRoughness, minPerceptualRoughness, 1)
		ccA := ccR * ccR
		ccA2 := ccA * ccA
		ccDenom := ndoth*ndoth*(ccA2-1) + 1
		ccD := ccA2 / (pi * ccDenom * ccDenom)
		ccGv := ndotl * float32(math.Sqrt(float64(ndotv*ndotv*(1-ccA2)+ccA2)))
		ccGl := ndotv * float32(math.Sqrt(float64(ndotl*ndotl*(1-ccA2)+ccA2)))
		ccVis := float32(0.5) / max(ccGv+ccGl, float32(1e-6))
		ccF := float32(dielectricF0) + (1-dielectricF0)*t5
		ccFView := float32(dielectricF0) + (1-dielectricF0)*pow5F32(1-ndotv)
		ccSpec := cc * ccF * ccD * ccVis * (1 - mat.specularCut)
		atten := 1 - cc*ccFView
		res = math3d.Vec3{
			X: res.X*atten + ccSpec,
			Y: res.Y*atten + ccSpec,
			Z: res.Z*atten + ccSpec,
		}
	}
	return res
}

// ShadePoint evaluates total outgoing linear RGB radiance at worldPos with surface normal and view direction viewDir (from surface toward the eye) under rig (ambient, directional, point, and spot lights) and mat, matching shade_pbr + emissive in [LitPBRWGSL].
//
// normal and viewDir do not need to be unit length; if either is degenerate, only ambient and emissive
// terms contribute. Call [LinearToSRGB] on the returned linear color to encode sRGB display output.
func ShadePoint(worldPos, normal, viewDir math3d.Vec3, mat PBRMaterial, rig LightRig) math3d.Vec3 {
	return ShadePointShadowed(worldPos, normal, viewDir, mat, rig, 1)
}

// ShadePointWithBackground evaluates [ShadePoint] and composites optical transmission from a linear RGB opaque scene background color behind the surface when mat.Transmission > 0, matching [ExtendedMaterialLitTransmissionWGSL] when clearcoat and base normals coincide.
func ShadePointWithBackground(worldPos, normal, viewDir math3d.Vec3, mat PBRMaterial, rig LightRig, background math3d.Vec3) math3d.Vec3 {
	lo := ShadePoint(worldPos, normal, viewDir, mat, rig)
	tr := clamp01(mat.Transmission)
	if tr <= 0 {
		return lo
	}
	nLenSq := normal.LenSq()
	vLenSq := viewDir.LenSq()
	if nLenSq <= minLightDirLenSq || vLenSq <= minLightDirLenSq {
		return lo
	}
	n := normal.Scale(float32(1.0 / math.Sqrt(float64(nLenSq))))
	v := viewDir.Scale(float32(1.0 / math.Sqrt(float64(vLenSq))))
	ndotv := max(n.Dot(v), float32(1e-4))
	m := clamp01(mat.Metallic)
	f0d := dielectricF0FromIOR(mat.IOR)
	f0 := math3d.Vec3{
		X: f0d + (mat.BaseColor.X-f0d)*m,
		Y: f0d + (mat.BaseColor.Y-f0d)*m,
		Z: f0d + (mat.BaseColor.Z-f0d)*m,
	}
	p5 := pow5F32(1 - ndotv)
	fView := math3d.Vec3{
		X: f0.X + (1-f0.X)*p5,
		Y: f0.Y + (1-f0.Y)*p5,
		Z: f0.Z + (1-f0.Z)*p5,
	}
	cc := clamp01(mat.Clearcoat)
	ccAtten := float32(1)
	if cc > 0 {
		fCCView := float32(dielectricF0) + (1-dielectricF0)*p5
		ccAtten = 1 - cc*fCCView
	}
	trWeight := (1 - m) * tr * ccAtten
	lo.X += (1 - fView.X) * trWeight * mat.BaseColor.X * background.X
	lo.Y += (1 - fView.Y) * trWeight * mat.BaseColor.Y * background.Y
	lo.Z += (1 - fView.Z) * trWeight * mat.BaseColor.Z * background.Z
	return lo
}

// ShadePointShadowed is [ShadePoint] with the first directional light (rig.Directional[0]) scaled by shadowVisibility, matching shade_pbr_shadowed in [LightWGSL] and the lighting of [LitPBRShadowWGSL]. Pass [EvaluateDirectionalShadow]'s result as shadowVisibility to reproduce a shadowed pixel on the CPU; 1 gives exactly [ShadePoint].
func ShadePointShadowed(worldPos, normal, viewDir math3d.Vec3, mat PBRMaterial, rig LightRig, shadowVisibility float32) math3d.Vec3 {
	return ShadePointVisibility(worldPos, normal, viewDir, mat, rig, LightVisibility{Directional0: shadowVisibility, Point0: 1, Spot0: 1})
}

// LightVisibility holds the shadow visibility in [0, 1] of the [LightRig] lights a shadow map can cover: the first directional light ([DirectionalShadowMap] or [VSMShadowMap], optionally tinted by Directional0Tint), the first point light (Point0, for [PointShadowMap]) or up to [MaxShadowedPointLights] point shadow atlas tiles (PointTiles, for [PointShadowAtlas]), and either the first spot light (Spot0, for [SpotShadowMap]) or up to [MaxShadowedSpotLights] spot shadow atlas tiles (SpotTiles, for [SpotShadowAtlas]). 1 leaves a light unshadowed and 0 removes its contribution; the ambient term and every other light are never shadowed.
type LightVisibility struct {
	Directional0 float32
	// Directional0Tint optionally supplies per-channel RGB shadow transmittance (for example from [EvaluateTransmissiveShadow]) multiplying Directional0 when HasDirectional0Tint is true.
	Directional0Tint    math3d.Vec3
	HasDirectional0Tint bool
	Point0              float32
	// PointTiles optionally supplies per-tile visibilities in [0, 1] for point shadow atlas tiles 0..MaxShadowedPointLights-1 (for example the slice from [EvaluatePointShadowAtlas]). When nil, tile 0 uses Point0 and tiles 1..MaxShadowedPointLights-1 default to 1 (unshadowed).
	PointTiles []float32
	Spot0      float32
	// SpotTiles optionally supplies per-tile visibilities in [0, 1] for spot shadow atlas tiles 0..MaxShadowedSpotLights-1 (for example the slice from [EvaluateSpotShadowAtlas]). When nil, tile 0 uses Spot0 and tiles 1..MaxShadowedSpotLights-1 default to 1 (unshadowed). When non-nil, tile i uses SpotTiles[i] for i < len(SpotTiles) and 1 otherwise.
	SpotTiles []float32
}

func (v LightVisibility) directional0RGB() math3d.Vec3 {
	if v.HasDirectional0Tint {
		return v.Directional0Tint.Scale(v.Directional0)
	}
	return math3d.Vec3{X: v.Directional0, Y: v.Directional0, Z: v.Directional0}
}

// pointVisibility returns the visibility in [0, 1] for point shadow tile (or 1 when unshadowed or out of range).
func (v LightVisibility) pointVisibility(tile int32) float32 {
	if tile < 0 || tile >= MaxShadowedPointLights {
		return 1
	}
	if v.PointTiles != nil {
		if int(tile) < len(v.PointTiles) {
			return v.PointTiles[tile]
		}
		return 1
	}
	if tile == 0 {
		return v.Point0
	}
	return 1
}

// spotVisibility returns the visibility in [0, 1] for spot shadow tile (or 1 when unshadowed or out of range).
func (v LightVisibility) spotVisibility(tile int32) float32 {
	if tile < 0 || tile >= MaxShadowedSpotLights {
		return 1
	}
	if v.SpotTiles != nil {
		if int(tile) < len(v.SpotTiles) {
			return v.SpotTiles[tile]
		}
		return 1
	}
	if tile == 0 {
		return v.Spot0
	}
	return 1
}

// ShadePointVisibility is [ShadePoint] with rig.Directional[0], rig.Point[0] and rig.Spot[0] scaled by the matching fields of vis, matching shade_pbr_visibility in [LightWGSL] and the lighting of [LitPBRShadowWGSL], [LitPBRSpotShadowWGSL] and [LitPBRPointShadowWGSL]. Pass [EvaluateSpotShadow] or [EvaluatePointShadow] results to reproduce a pixel those shaders draw.
func ShadePointVisibility(worldPos, normal, viewDir math3d.Vec3, mat PBRMaterial, rig LightRig, vis LightVisibility) math3d.Vec3 {
	return ShadePointLayered(worldPos, normal, viewDir, mat, rig, vis, scene3d.LayerDefault)
}

// ShadePointLayered is [ShadePointVisibility] restricted to the lights in rig whose
// LightMask intersects layer (zero layer defaults to [scene3d.LayerDefault], zero
// LightMask defaults to [scene3d.LayerAll]), matching shade_pbr_layered in [LightWGSL].
func ShadePointLayered(worldPos, normal, viewDir math3d.Vec3, mat PBRMaterial, rig LightRig, vis LightVisibility, layer uint32) math3d.Vec3 {
	effLayer := EffectiveLayer(layer)
	amb := rig.Ambient.Color.Scale(rig.Ambient.Intensity).Add(rig.Hemisphere.Evaluate(normal))
	tr := clamp01(mat.Transmission)
	cc := clamp01(mat.Clearcoat)
	ambScale := 1 - tr
	nLenSq := normal.LenSq()
	vLenSq := viewDir.LenSq()
	if nLenSq <= minLightDirLenSq || vLenSq <= minLightDirLenSq {
		return math3d.Vec3{
			X: amb.X*mat.BaseColor.X*ambScale + mat.Emissive.X,
			Y: amb.Y*mat.BaseColor.Y*ambScale + mat.Emissive.Y,
			Z: amb.Z*mat.BaseColor.Z*ambScale + mat.Emissive.Z,
		}
	}
	n := normal.Scale(float32(1.0 / math.Sqrt(float64(nLenSq))))
	v := viewDir.Scale(float32(1.0 / math.Sqrt(float64(vLenSq))))
	var ccAmb math3d.Vec3
	if cc > 0 {
		ndotv := max(n.Dot(v), float32(1e-4))
		fCCView := float32(dielectricF0) + (1-dielectricF0)*pow5F32(1-ndotv)
		ambScale *= 1 - cc*fCCView
		ccAmb = amb.Scale(cc * fCCView)
	}
	const pi = float32(3.14159265)
	ambBase := mat.BaseColor
	ssA := sanitizeUnit(mat.Subsurface.Amount)
	var ssColor math3d.Vec3
	ssWrap := SubsurfaceWrap(mat.Subsurface.Radius, mat.Curvature)
	if ssA > 0 {
		ssTint := math3d.Vec3{
			X: sanitizeNonNegativeFinite(mat.Subsurface.Color[0]),
			Y: sanitizeNonNegativeFinite(mat.Subsurface.Color[1]),
			Z: sanitizeNonNegativeFinite(mat.Subsurface.Color[2]),
		}
		ambBase = math3d.Vec3{
			X: mat.BaseColor.X * (1 - ssA + ssA*ssTint.X),
			Y: mat.BaseColor.Y * (1 - ssA + ssA*ssTint.Y),
			Z: mat.BaseColor.Z * (1 - ssA + ssA*ssTint.Z),
		}
		w := ssA * (1 - clamp01(mat.Metallic)) * (1 - tr) / pi
		ssColor = math3d.Vec3{X: w * mat.BaseColor.X * ssTint.X, Y: w * mat.BaseColor.Y * ssTint.Y, Z: w * mat.BaseColor.Z * ssTint.Z}
	}
	var sheenAmb math3d.Vec3
	if sheenActive(mat.Sheen) {
		e := sheenAlbedo(n.Dot(v), sanitizeUnit(mat.Sheen.Roughness))
		ambScale *= 1 - sheenMax(mat.Sheen)*e
		sheenAmb = math3d.Vec3{
			X: amb.X * sanitizeNonNegativeFinite(mat.Sheen.Color[0]) * e,
			Y: amb.Y * sanitizeNonNegativeFinite(mat.Sheen.Color[1]) * e,
			Z: amb.Z * sanitizeNonNegativeFinite(mat.Sheen.Color[2]) * e,
		}
		if cc > 0 {
			ndotv := max(n.Dot(v), float32(1e-4))
			sheenAmb = sheenAmb.Scale(1 - cc*(float32(dielectricF0)+(1-dielectricF0)*pow5F32(1-ndotv)))
		}
	}
	lo := math3d.Vec3{
		X: amb.X*ambBase.X*ambScale + ccAmb.X + mat.Emissive.X,
		Y: amb.Y*ambBase.Y*ambScale + ccAmb.Y + mat.Emissive.Y,
		Z: amb.Z*ambBase.Z*ambScale + ccAmb.Z + mat.Emissive.Z,
	}
	lo = lo.Add(sheenAmb)
	blColor := math3d.Vec3{
		X: sanitizeNonNegativeFinite(mat.Backlight.Color[0]),
		Y: sanitizeNonNegativeFinite(mat.Backlight.Color[1]),
		Z: sanitizeNonNegativeFinite(mat.Backlight.Color[2]),
	}
	hasBacklight := blColor.X > 0 || blColor.Y > 0 || blColor.Z > 0
	invPiBacklight := blColor.Scale(1.0 / pi)

	nDir := min(len(rig.Directional), MaxDirectionalLights)
	for i := range nDir {
		dl := rig.Directional[i]
		if dl.EffectiveLightMask()&effLayer == 0 {
			continue
		}
		mat.specularCut = dl.SpecularCut
		dLenSq := dl.Direction.LenSq()
		if dLenSq <= minLightDirLenSq {
			continue
		}
		l := dl.Direction.Scale(float32(-1.0 / math.Sqrt(float64(dLenSq))))
		ndotl := n.Dot(l)
		dvis := math3d.Vec3{X: 1, Y: 1, Z: 1}
		if i == 0 {
			dvis = vis.directional0RGB()
		}
		if ndotl > 0 {
			brdf := EvaluatePBR(n, v, l, mat)
			rad := math3d.Vec3{
				X: dl.Color.X * dvis.X * dl.Intensity * ndotl,
				Y: dl.Color.Y * dvis.Y * dl.Intensity * ndotl,
				Z: dl.Color.Z * dvis.Z * dl.Intensity * ndotl,
			}
			lo.X += brdf.X * rad.X
			lo.Y += brdf.Y * rad.Y
			lo.Z += brdf.Z * rad.Z
		} else if ndotl < 0 && hasBacklight {
			rad := math3d.Vec3{
				X: dl.Color.X * dvis.X * dl.Intensity * (-ndotl),
				Y: dl.Color.Y * dvis.Y * dl.Intensity * (-ndotl),
				Z: dl.Color.Z * dvis.Z * dl.Intensity * (-ndotl),
			}
			lo.X += invPiBacklight.X * rad.X
			lo.Y += invPiBacklight.Y * rad.Y
			lo.Z += invPiBacklight.Z * rad.Z
		}
		if ssA > 0 {
			st := subsurfaceTerm(ndotl, ssWrap)
			rad := math3d.Vec3{
				X: dl.Color.X * dvis.X * dl.Intensity * st,
				Y: dl.Color.Y * dvis.Y * dl.Intensity * st,
				Z: dl.Color.Z * dvis.Z * dl.Intensity * st,
			}
			lo.X += ssColor.X * rad.X
			lo.Y += ssColor.Y * rad.Y
			lo.Z += ssColor.Z * rad.Z
		}
	}

	nPt := min(len(rig.Point), MaxPointLights)
	for i := range nPt {
		pl := rig.Point[i]
		if pl.EffectiveLightMask()&effLayer == 0 {
			continue
		}
		mat.specularCut = pl.SpecularCut
		toLight := pl.Position.Sub(worldPos)
		distSq := toLight.LenSq()
		atten := PointLightAttenuation(distSq, pl.Range)
		if atten <= 0 || distSq <= minLightDirLenSq {
			continue
		}
		l := toLight.Scale(float32(1.0 / math.Sqrt(float64(distSq))))
		ndotl := n.Dot(l)
		pvis := vis.pointVisibility(rig.pointShadowTile(i))
		if ndotl > 0 {
			brdf := EvaluatePBR(n, v, l, mat)
			rad := pl.Color.Scale(pl.Intensity * atten * ndotl * pvis)
			if pl.Projector != nil {
				cookie := EvaluatePointCookie(pl, worldPos)
				rad = math3d.Vec3{X: rad.X * cookie.X, Y: rad.Y * cookie.Y, Z: rad.Z * cookie.Z}
			}
			lo.X += brdf.X * rad.X
			lo.Y += brdf.Y * rad.Y
			lo.Z += brdf.Z * rad.Z
		} else if ndotl < 0 && hasBacklight {
			rad := pl.Color.Scale(pl.Intensity * atten * (-ndotl) * pvis)
			if pl.Projector != nil {
				cookie := EvaluatePointCookie(pl, worldPos)
				rad = math3d.Vec3{X: rad.X * cookie.X, Y: rad.Y * cookie.Y, Z: rad.Z * cookie.Z}
			}
			lo.X += invPiBacklight.X * rad.X
			lo.Y += invPiBacklight.Y * rad.Y
			lo.Z += invPiBacklight.Z * rad.Z
		}
		if ssA > 0 {
			rad := pl.Color.Scale(pl.Intensity * atten * subsurfaceTerm(ndotl, ssWrap) * pvis)
			if pl.Projector != nil {
				cookie := EvaluatePointCookie(pl, worldPos)
				rad = math3d.Vec3{X: rad.X * cookie.X, Y: rad.Y * cookie.Y, Z: rad.Z * cookie.Z}
			}
			lo.X += ssColor.X * rad.X
			lo.Y += ssColor.Y * rad.Y
			lo.Z += ssColor.Z * rad.Z
		}
	}

	nSpot := min(len(rig.Spot), MaxSpotLights)
	for i := range nSpot {
		sl := rig.Spot[i]
		if sl.EffectiveLightMask()&effLayer == 0 {
			continue
		}
		mat.specularCut = sl.SpecularCut
		dir, ok := spotUnitDirection(sl)
		if !ok {
			continue
		}
		toLight := sl.Position.Sub(worldPos)
		distSq := toLight.LenSq()
		if distSq <= minLightDirLenSq {
			continue
		}
		l := toLight.Scale(float32(1.0 / math.Sqrt(float64(distSq))))
		scale, offset := sl.ConeScaleOffset()
		atten := PointLightAttenuation(distSq, sl.Range) * SpotConeAttenuation(dir, l, scale, offset)
		if atten <= 0 {
			continue
		}
		ndotl := n.Dot(l)
		svis := vis.spotVisibility(rig.spotShadowTile(i))
		if ndotl > 0 {
			brdf := EvaluatePBR(n, v, l, mat)
			cookie := EvaluateSpotCookie(sl, worldPos)
			rad := sl.Color.Scale(sl.Intensity * atten * ndotl * svis)
			lo.X += brdf.X * rad.X * cookie.X
			lo.Y += brdf.Y * rad.Y * cookie.Y
			lo.Z += brdf.Z * rad.Z * cookie.Z
		} else if ndotl < 0 && hasBacklight {
			cookie := EvaluateSpotCookie(sl, worldPos)
			rad := sl.Color.Scale(sl.Intensity * atten * (-ndotl) * svis)
			lo.X += invPiBacklight.X * rad.X * cookie.X
			lo.Y += invPiBacklight.Y * rad.Y * cookie.Y
			lo.Z += invPiBacklight.Z * rad.Z * cookie.Z
		}
		if ssA > 0 {
			cookie := EvaluateSpotCookie(sl, worldPos)
			rad := sl.Color.Scale(sl.Intensity * atten * subsurfaceTerm(ndotl, ssWrap) * svis)
			lo.X += ssColor.X * rad.X * cookie.X
			lo.Y += ssColor.Y * rad.Y * cookie.Y
			lo.Z += ssColor.Z * rad.Z * cookie.Z
		}
	}
	return lo
}

// LinearToSRGBChannel converts a single linear light channel in [0, 1] (clamped) to sRGB using the
// IEC 61966-2-1 transfer function, matching linear_to_srgb_channel in [LightWGSL].
func LinearToSRGBChannel(c float32) float32 {
	x := clamp01(c)
	if x <= 0.0031308 {
		return 12.92 * x
	}
	return float32(1.055*math.Pow(float64(x), 1.0/2.4) - 0.055)
}

// LinearToSRGB converts a linear RGB triple (clamped to [0, 1] per channel) to sRGB, matching
// linear_to_srgb in [LightWGSL].
func LinearToSRGB(rgb math3d.Vec3) math3d.Vec3 {
	return math3d.Vec3{
		X: LinearToSRGBChannel(rgb.X),
		Y: LinearToSRGBChannel(rgb.Y),
		Z: LinearToSRGBChannel(rgb.Z),
	}
}

// SRGBToLinearChannel decodes a single sRGB-encoded channel in [0, 1] (clamped, NaN to 0) to linear light using the IEC 61966-2-1 transfer function; it is the inverse of [LinearToSRGBChannel].
func SRGBToLinearChannel(c float32) float32 {
	x := clamp01(c)
	if x <= 0.04045 {
		return x / 12.92
	}
	return float32(math.Pow(float64((x+0.055)/1.055), 2.4))
}

// SRGBToLinear decodes an sRGB triple (clamped to [0, 1] per channel) to linear RGB; it is the inverse of [LinearToSRGB].
func SRGBToLinear(rgb math3d.Vec3) math3d.Vec3 {
	return math3d.Vec3{
		X: SRGBToLinearChannel(rgb.X),
		Y: SRGBToLinearChannel(rgb.Y),
		Z: SRGBToLinearChannel(rgb.Z),
	}
}

func validLinearColor(c math3d.Vec3) bool {
	return finite3(c) && c.X >= 0 && c.Y >= 0 && c.Z >= 0
}

func clampRange(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func putVec4(b []byte, v math3d.Vec4) {
	_ = b[15]
	binary.LittleEndian.PutUint32(b[0:4], math.Float32bits(v.X))
	binary.LittleEndian.PutUint32(b[4:8], math.Float32bits(v.Y))
	binary.LittleEndian.PutUint32(b[8:12], math.Float32bits(v.Z))
	binary.LittleEndian.PutUint32(b[12:16], math.Float32bits(v.W))
}
