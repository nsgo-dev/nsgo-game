package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"math"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// Bind group slots, binding indices, and uniform byte size for the baked-lightmap PBR pipeline ([PBRLightmapWGSL], [NewPBRLightmapPipeline], and [GPUPBRLightmap]).
const (
	// PBRLightmapMaterialGroup is the bind group index [PBRLightmapWGSL] reserves for a [GPUMaterial] (material uniform buffer plus base color, metallic-roughness, normal, occlusion, and emissive texture/sampler pairs) alongside [CameraGroup] (group 0) and [LightGroup] (group 1). It occupies group 2, matching [PBRDrawGroup] in [LitPBRWGSL].
	PBRLightmapMaterialGroup = 2

	// PBRLightmapGroup is the bind group index [PBRLightmapWGSL] and [PBRLightmapBindingsWGSL] reserve for [GPUPBRLightmap] (per-draw transform, atlas UV transform, lightmap encoding parameters, and baked lightmap texture/sampler), parallel to [FogGroup] and [IBLGroup] at group 3.
	PBRLightmapGroup = 3

	// PBRLightmapUniformBinding is the @binding index of the uniform block inside [PBRLightmapGroup].
	PBRLightmapUniformBinding uint32 = 0
	// PBRLightmapTextureBinding is the @binding index of the 2D baked lightmap texture inside [PBRLightmapGroup].
	PBRLightmapTextureBinding uint32 = 1
	// PBRLightmapSamplerBinding is the @binding index of the baked lightmap sampler inside [PBRLightmapGroup].
	PBRLightmapSamplerBinding uint32 = 2
	// PBRLightmapDirectionalTextureBinding is the @binding index of the 2D linear L1 dominant-direction lightmap texture inside [PBRLightmapGroup] (bindings 3..6 remain reserved for optional lit decal bindings).
	PBRLightmapDirectionalTextureBinding uint32 = 7
	// PBRLightmapShadowmaskTextureBinding is the @binding index of the 2D linear RGBA8 shadowmask texture inside [PBRLightmapGroup].
	PBRLightmapShadowmaskTextureBinding uint32 = 8

	// PBRLightmapUniformSize is the byte size of struct PBRLightmapUniform in [PBRLightmapBindingsWGSL]: model (64) + normal_matrix (64) + uv_transform (16) + lm_params (16) + ambient_fallback (16) + tex_uv_transform (16) + dir_params (16) + shadowmask_targets (16) = 224 bytes.
	PBRLightmapUniformSize = 2*64 + 6*16
)

// ShadowmaskLightKind identifies which light array in [LightRig] a shadowmask RGBA channel modulates.
type ShadowmaskLightKind uint8

const (
	// ShadowmaskNone disables shadowmask modulation for this channel.
	ShadowmaskNone ShadowmaskLightKind = iota
	// ShadowmaskDirectional targets LightRig.Directional[Index].
	ShadowmaskDirectional
	// ShadowmaskPoint targets LightRig.Point[Index].
	ShadowmaskPoint
	// ShadowmaskSpot targets LightRig.Spot[Index].
	ShadowmaskSpot
)

// ShadowmaskChannel binds one RGBA channel (0=R, 1=G, 2=B, 3=A) of a baked shadowmask texture to a real-time [LightRig] light slot.
type ShadowmaskChannel struct {
	Kind  ShadowmaskLightKind
	Index int
}

// Validate checks that c references a valid light kind and in-range [LightRig] slot.
func (c ShadowmaskChannel) Validate() error {
	switch c.Kind {
	case ShadowmaskNone:
		return nil
	case ShadowmaskDirectional:
		if c.Index < 0 || c.Index >= MaxDirectionalLights {
			return fmt.Errorf("%w: shadowmask directional light index %d out of range [0, %d)", ErrInvalidLightmap, c.Index, MaxDirectionalLights)
		}
		return nil
	case ShadowmaskPoint:
		if c.Index < 0 || c.Index >= MaxPointLights {
			return fmt.Errorf("%w: shadowmask point light index %d out of range [0, %d)", ErrInvalidLightmap, c.Index, MaxPointLights)
		}
		return nil
	case ShadowmaskSpot:
		if c.Index < 0 || c.Index >= MaxSpotLights {
			return fmt.Errorf("%w: shadowmask spot light index %d out of range [0, %d)", ErrInvalidLightmap, c.Index, MaxSpotLights)
		}
		return nil
	default:
		return fmt.Errorf("%w: unknown shadowmask light kind %d", ErrInvalidLightmap, c.Kind)
	}
}

// Encode packs c into the compact uint32 slot code expected by struct PBRLightmapUniform.shadowmask_targets in [PBRLightmapBindingsWGSL].
func (c ShadowmaskChannel) Encode() uint32 {
	switch c.Kind {
	case ShadowmaskDirectional:
		if c.Index >= 0 && c.Index < MaxDirectionalLights {
			return uint32(1 + c.Index)
		}
	case ShadowmaskPoint:
		if c.Index >= 0 && c.Index < MaxPointLights {
			return uint32(16 + c.Index)
		}
	case ShadowmaskSpot:
		if c.Index >= 0 && c.Index < MaxSpotLights {
			return uint32(32 + c.Index)
		}
	}
	return 0
}

// MaterialBindingsWGSLForGroup returns [MaterialBindingsWGSL] with every @group(1) binding moved to @group(group), for pipelines whose group 1 already holds another bind group such as [LightGroup].
func MaterialBindingsWGSLForGroup(group uint32) string {
	return strings.ReplaceAll(MaterialBindingsWGSL, "@group(1)", fmt.Sprintf("@group(%d)", group))
}

// pbrLightmapUniformStructWGSL declares the uniform struct shared by [PBRLightmapBindingsWGSL] and [PBRLightmapBindingsWGSLForGroup].
const pbrLightmapUniformStructWGSL = `struct PBRLightmapUniform {
	model: mat4x4<f32>,
	normal_matrix: mat4x4<f32>,
	uv_transform: vec4<f32>,
	lm_params: vec4<f32>,
	ambient_fallback: vec4<f32>,
	tex_uv_transform: vec4<f32>,
	dir_params: vec4<f32>,
	shadowmask_targets: vec4<u32>,
}

`

// pbrLightmapDecodeWGSL declares lightmap decoding and direct-only PBR shading helpers used by [PBRLightmapWGSL]. It uses only pow and algebraic math (no exp, exp2, log, or log2) so it executes identically on hardware backends and NSGo's software GPU VM (nsgo-dev/nsgo#2334).
const pbrLightmapDecodeWGSL = `fn pbr_srgb_to_linear_channel(c: f32) -> f32 {
	if (c <= 0.04045) {
		return c / 12.92;
	}
	return pow((c + 0.055) / 1.055, 2.4);
}

fn pbr_srgb_to_linear(c: vec3<f32>) -> vec3<f32> {
	return vec3<f32>(
		pbr_srgb_to_linear_channel(c.x),
		pbr_srgb_to_linear_channel(c.y),
		pbr_srgb_to_linear_channel(c.z),
	);
}

fn pbr_decode_lightmap(sample: vec4<f32>, encoding: f32, max_range: f32) -> vec3<f32> {
	if (encoding < 0.5) {
		return sample.rgb;
	}
	if (encoding < 1.5) {
		let clamped = clamp(sample.rgb, vec3<f32>(0.0, 0.0, 0.0), vec3<f32>(1.0, 1.0, 1.0));
		return pbr_srgb_to_linear(clamped);
	}
	if (encoding < 2.5) {
		return sample.rgb * (sample.a * max_range);
	}
	let d = max(sample.a, 1.0 / 255.0);
	return sample.rgb / d;
}

fn pbr_specular_brdf(n: vec3<f32>, v: vec3<f32>, l: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32) -> vec3<f32> {
	let ndotl = dot(n, l);
	let ndotv_raw = dot(n, v);
	if (ndotl <= 0.0 || ndotv_raw <= 0.0) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let ndotv = max(ndotv_raw, 1e-4);
	let m = clamp(metallic, 0.0, 1.0);
	let r = clamp(roughness, 0.045, 1.0);
	let a = r * r;
	let a2 = a * a;
	let pi = 3.14159265;
	let f0 = mix(vec3<f32>(0.04, 0.04, 0.04), base_color, m);
	let h_raw = v + l;
	let h_len2 = dot(h_raw, h_raw);
	if (h_len2 <= 1e-8) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let h = h_raw / sqrt(h_len2);
	let ndoth = max(dot(n, h), 0.0);
	let vdoth = max(dot(v, h), 0.0);

	let denom = ndoth * ndoth * (a2 - 1.0) + 1.0;
	let d = a2 / (pi * denom * denom);

	let gv = ndotl * sqrt(max(ndotv * ndotv * (1.0 - a2) + a2, 0.0));
	let gl = ndotv * sqrt(max(ndotl * ndotl * (1.0 - a2) + a2, 0.0));
	let vis = 0.5 / max(gv + gl, 1e-6);

	let t = clamp(1.0 - vdoth, 0.0, 1.0);
	let t2 = t * t;
	let f = f0 + (vec3<f32>(1.0, 1.0, 1.0) - f0) * (t2 * t2 * t);
	return d * vis * f;
}

fn pbr_directional_lightmap_dir(geom_n: vec3<f32>, dir_sample: vec4<f32>) -> vec3<f32> {
	let raw = dir_sample.xyz * 2.0 - vec3<f32>(1.0, 1.0, 1.0);
	let len2 = dot(raw, raw);
	if (len2 > 1e-6) {
		return raw / sqrt(len2);
	}
	return geom_n;
}

fn pbr_directional_lightmap_diffuse_mod(geom_n: vec3<f32>, n: vec3<f32>, dir_sample: vec4<f32>) -> f32 {
	let coherence = clamp(dir_sample.w, 0.0, 1.0);
	if (coherence <= 1e-4) {
		return 1.0;
	}
	let dom_dir = pbr_directional_lightmap_dir(geom_n, dir_sample);
	let hl_n = clamp(dot(n, dom_dir) * 0.5 + 0.5, 0.0, 1.0);
	let hl_g = max(clamp(dot(geom_n, dom_dir) * 0.5 + 0.5, 0.0, 1.0), 0.125);
	let ratio = clamp(hl_n / hl_g, 0.0, 2.0);
	return mix(1.0, ratio, coherence);
}

fn pbr_directional_lightmap_specular(geom_n: vec3<f32>, n: vec3<f32>, v: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, baked_irr: vec3<f32>, dir_sample: vec4<f32>, spec_scale: f32) -> vec3<f32> {
	let coherence = clamp(dir_sample.w, 0.0, 1.0);
	if (coherence <= 1e-4 || spec_scale <= 0.0) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let dom_dir = pbr_directional_lightmap_dir(geom_n, dir_sample);
	let ndotl = max(dot(n, dom_dir), 0.0);
	if (ndotl <= 0.0) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let geom_ndotl = max(dot(geom_n, dom_dir), 0.25);
	let radiance = baked_irr * (3.14159265 * coherence * spec_scale / geom_ndotl);
	return pbr_specular_brdf(n, v, dom_dir, base_color, metallic, roughness) * radiance * ndotl;
}

fn pbr_shadowmask_channel_for(kind_slot: u32, sm: vec4<f32>) -> f32 {
	if (pbr_lm.dir_params.z < 0.5) {
		return 1.0;
	}
	var vis = 1.0;
	if (pbr_lm.shadowmask_targets.x == kind_slot) {
		vis = min(vis, clamp(sm.x, 0.0, 1.0));
	}
	if (pbr_lm.shadowmask_targets.y == kind_slot) {
		vis = min(vis, clamp(sm.y, 0.0, 1.0));
	}
	if (pbr_lm.shadowmask_targets.z == kind_slot) {
		vis = min(vis, clamp(sm.z, 0.0, 1.0));
	}
	if (pbr_lm.shadowmask_targets.w == kind_slot) {
		vis = min(vis, clamp(sm.w, 0.0, 1.0));
	}
	return vis;
}

fn shade_pbr_direct_shadowmasked(world_pos: vec3<f32>, normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, draw_layer: u32, dir0_rt_vis: f32, sm_sample: vec4<f32>) -> vec3<f32> {
	let n = normalize(normal);
	let v = normalize(view_dir);
	var lo = vec3<f32>(0.0, 0.0, 0.0);
	let dir_count = lights.counts.x;
	for (var di: u32 = 0u; di < 4u; di = di + 1u) {
		if (di >= dir_count) {
			break;
		}
		if (!light_mask_matches(light_mask_u32(lights.dir_masks, di), draw_layer)) {
			continue;
		}
		let dl = lights.directional[di];
		let l = dl.to_light.xyz;
		let ndotl = max(dot(n, l), 0.0);
		if (ndotl > 0.0) {
			var vis = pbr_shadowmask_channel_for(1u + di, sm_sample);
			if (di == 0u) {
				vis = min(clamp(dir0_rt_vis, 0.0, 1.0), vis);
			}
			if (vis > 0.0) {
				lo = lo + pbr_brdf(n, v, l, base_color, metallic, roughness) * dl.color.xyz * (ndotl * vis);
			}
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
		let to_light = pl.position_range.xyz - world_pos;
		let dist_sq = dot(to_light, to_light);
		let atten = point_light_attenuation(dist_sq, pl.position_range.w);
		if (atten > 0.0 && dist_sq > 1e-12) {
			let l = to_light / sqrt(dist_sq);
			let ndotl = max(dot(n, l), 0.0);
			let vis = pbr_shadowmask_channel_for(16u + pi_idx, sm_sample);
			if (ndotl > 0.0 && vis > 0.0) {
				if (lights.point_cookie_uv[pi_idx].z > 0.0) {
					let cookie = sample_point_cookie(-l, lights.point_cookie_inv_rot[pi_idx], lights.point_cookie_uv[pi_idx]);
					lo = lo + pbr_brdf(n, v, l, base_color, metallic, roughness) * (pl.color.xyz * cookie * (atten * ndotl * vis));
				} else {
					lo = lo + pbr_brdf(n, v, l, base_color, metallic, roughness) * (pl.color.xyz * (atten * ndotl * vis));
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
		let to_light = sl.position_range.xyz - world_pos;
		let dist_sq = dot(to_light, to_light);
		if (dist_sq > 1e-12) {
			let l = to_light / sqrt(dist_sq);
			let atten = point_light_attenuation(dist_sq, sl.position_range.w) * spot_cone_attenuation(sl.direction_scale.xyz, l, sl.direction_scale.w, sl.color_offset.w);
			let ndotl = max(dot(n, l), 0.0);
			let vis = pbr_shadowmask_channel_for(32u + si, sm_sample);
			if (atten > 0.0 && ndotl > 0.0 && vis > 0.0) {
				let cookie = sample_spot_cookie(world_pos, lights.spot_cookie_vp[si], lights.spot_cookie_uv[si]);
				lo = lo + pbr_brdf(n, v, l, base_color, metallic, roughness) * (sl.color_offset.xyz * cookie * (atten * ndotl * vis));
			}
		}
	}
	return lo;
}

fn shade_pbr_direct_layered(world_pos: vec3<f32>, normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, draw_layer: u32) -> vec3<f32> {
	return shade_pbr_direct_shadowmasked(world_pos, normal, view_dir, base_color, metallic, roughness, draw_layer, 1.0, vec4<f32>(1.0, 1.0, 1.0, 1.0));
}

fn shade_pbr_direct(world_pos: vec3<f32>, normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32) -> vec3<f32> {
	return shade_pbr_direct_layered(world_pos, normal, view_dir, base_color, metallic, roughness, 1u);
}
`

// PBRLightmapBindingsWGSL declares the [PBRLightmapGroup] (@group(3)) uniform buffer, lightmap texture, sampler, directional lightmap texture, and shadowmask texture together with pbr_decode_lightmap, directional normal-map modulation, and shade_pbr_direct_shadowmasked. Prepend [CameraWGSL], [LightWGSL], and [MaterialBindingsWGSLForGroup](2) before it.
const PBRLightmapBindingsWGSL = pbrLightmapUniformStructWGSL + `@group(3) @binding(0) var<uniform> pbr_lm: PBRLightmapUniform;
@group(3) @binding(1) var pbr_lightmap_tex: texture_2d<f32>;
@group(3) @binding(2) var pbr_lightmap_samp: sampler;
@group(3) @binding(7) var pbr_dir_lightmap_tex: texture_2d<f32>;
@group(3) @binding(8) var pbr_shadowmask_tex: texture_2d<f32>;

` + pbrLightmapDecodeWGSL

// PBRLightmapBindingsWGSLForGroup returns [PBRLightmapBindingsWGSL] with the lightmap uniform, textures, and sampler placed at @group(group).
func PBRLightmapBindingsWGSLForGroup(group uint32) string {
	return pbrLightmapUniformStructWGSL + fmt.Sprintf(`@group(%d) @binding(0) var<uniform> pbr_lm: PBRLightmapUniform;
@group(%d) @binding(1) var pbr_lightmap_tex: texture_2d<f32>;
@group(%d) @binding(2) var pbr_lightmap_samp: sampler;
@group(%d) @binding(7) var pbr_dir_lightmap_tex: texture_2d<f32>;
@group(%d) @binding(8) var pbr_shadowmask_tex: texture_2d<f32>;

`, group, group, group, group, group) + pbrLightmapDecodeWGSL
}

// PBRLightmapSpecularIBLWGSL returns portable WGSL declarations for reflection-probe and sky specular IBL placed at @group(group) starting at baseBinding (uniform, cube0, cube1, sky cube, sampler). It evaluates only the specular reflection lobe (evaluate_pbr_lightmap_specular_ibl) so baked lightmap diffuse irradiance is never double-counted with SH diffuse IBL.
func PBRLightmapSpecularIBLWGSL(group, baseBinding uint32) string {
	return probeIBLWGSLStruct + fmt.Sprintf(`@group(%d) @binding(%d) var<uniform> probe_ibl: ProbeIBLUniform;
@group(%d) @binding(%d) var probe_ibl_cube0: texture_cube<f32>;
@group(%d) @binding(%d) var probe_ibl_cube1: texture_cube<f32>;
@group(%d) @binding(%d) var probe_ibl_sky: texture_cube<f32>;
@group(%d) @binding(%d) var probe_ibl_sampler: sampler;

`, group, baseBinding, group, baseBinding+1, group, baseBinding+2, group, baseBinding+3, group, baseBinding+4) + `fn pbr_lm_slab_tmax(pos: f32, dir: f32, bmin: f32, bmax: f32) -> f32 {
	if (abs(dir) < 1e-6) {
		return 1e30;
	}
	let t1 = (bmin - pos) / dir;
	let t2 = (bmax - pos) / dir;
	return max(t1, t2);
}

fn pbr_lm_box_project_dir(world_pos: vec3<f32>, refl_dir: vec3<f32>, probe_pos: vec3<f32>, box_min: vec3<f32>, box_max: vec3<f32>) -> vec3<f32> {
	let len2 = dot(refl_dir, refl_dir);
	var dir = vec3<f32>(0.0, 1.0, 0.0);
	if (len2 > 1e-12) {
		dir = refl_dir / sqrt(len2);
	}
	let tx = pbr_lm_slab_tmax(world_pos.x, dir.x, box_min.x, box_max.x);
	let ty = pbr_lm_slab_tmax(world_pos.y, dir.y, box_min.y, box_max.y);
	let tz = pbr_lm_slab_tmax(world_pos.z, dir.z, box_min.z, box_max.z);
	let dist = min(min(tx, ty), tz);
	if (dist <= 0.0 || dist > 1e29) {
		return dir;
	}
	let hit_pos = world_pos + dir * dist;
	let offset = hit_pos - probe_pos;
	let olen2 = dot(offset, offset);
	if (olen2 < 1e-12) {
		return dir;
	}
	return offset / sqrt(olen2);
}

fn pbr_lm_env_brdf_approx(f0: vec3<f32>, roughness: f32, n_dot_v: f32) -> vec3<f32> {
	let c0 = vec4<f32>(-1.0, -0.0275, -0.572, 0.022);
	let c1 = vec4<f32>(1.0, 0.0425, 1.04, -0.04);
	let r = roughness * c0 + c1;
	let a004 = min(r.x * r.x, pow(2.0, -9.28 * n_dot_v)) * r.x + r.y;
	let ab = vec2<f32>(-1.04, 1.04) * a004 + r.zw;
	return f0 * ab.x + vec3<f32>(ab.y);
}

fn pbr_lm_sample_probe_specular(world_pos: vec3<f32>, refl_dir: vec3<f32>, roughness: f32) -> vec3<f32> {
	let len2 = dot(refl_dir, refl_dir);
	var r = vec3<f32>(0.0, 1.0, 0.0);
	if (len2 > 1e-12) {
		r = refl_dir / sqrt(len2);
	}
	var d0 = r;
	if (probe_ibl.probe0_min.w > 0.5) {
		d0 = pbr_lm_box_project_dir(world_pos, r, probe_ibl.probe0_pos.xyz, probe_ibl.probe0_min.xyz, probe_ibl.probe0_max.xyz);
	}
	var d1 = r;
	if (probe_ibl.probe1_min.w > 0.5) {
		d1 = pbr_lm_box_project_dir(world_pos, r, probe_ibl.probe1_pos.xyz, probe_ibl.probe1_min.xyz, probe_ibl.probe1_max.xyz);
	}
	let c0 = textureSampleLevel(probe_ibl_cube0, probe_ibl_sampler, d0, roughness * probe_ibl.probe0_max.w).rgb;
	let c1 = textureSampleLevel(probe_ibl_cube1, probe_ibl_sampler, d1, roughness * probe_ibl.probe1_max.w).rgb;
	let cs = textureSampleLevel(probe_ibl_sky, probe_ibl_sampler, r, roughness * probe_ibl.params.z).rgb;
	return c0 * probe_ibl.probe0_pos.w + c1 * probe_ibl.probe1_pos.w + cs * probe_ibl.params.y;
}

fn evaluate_pbr_lightmap_specular_ibl(world_pos: vec3<f32>, normal: vec3<f32>, view_dir: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, ao: f32) -> vec3<f32> {
	if (probe_ibl.params.x <= 0.0) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let n_len2 = dot(normal, normal);
	var n = vec3<f32>(0.0, 1.0, 0.0);
	if (n_len2 > 1e-12) {
		n = normal / sqrt(n_len2);
	}
	let v_len2 = dot(view_dir, view_dir);
	var v = vec3<f32>(0.0, 0.0, 1.0);
	if (v_len2 > 1e-12) {
		v = view_dir / sqrt(v_len2);
	}
	let m = clamp(metallic, 0.0, 1.0);
	let rough = clamp(roughness, 0.0, 1.0);
	let n_dot_v = max(dot(n, v), 0.0);
	let f0 = mix(vec3<f32>(0.04, 0.04, 0.04), base_color, m);
	let r = reflect(-v, n);
	let prefiltered = pbr_lm_sample_probe_specular(world_pos, r, rough);
	let brdf = pbr_lm_env_brdf_approx(f0, rough, n_dot_v);
	return prefiltered * brdf * (ao * probe_ibl.params.x);
}
`
}

// pbrLightmapStagesHeadWGSL holds the UV1 vertex stage and fragment shading body up to linear radiance lit and out_alpha.
const pbrLightmapStagesHeadWGSL = `
struct PBRLightmapVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv0: vec2<f32>,
	@location(3) uv1: vec2<f32>,
}

struct PBRLightmapVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world_pos: vec3<f32>,
	@location(1) world_normal: vec3<f32>,
	@location(2) uv0: vec2<f32>,
	@location(3) uv1: vec2<f32>,
}

@vertex
fn vs_main(in: PBRLightmapVertexIn) -> PBRLightmapVertexOut {
	var out: PBRLightmapVertexOut;
	let world = pbr_lm.model * vec4<f32>(in.pos, 1.0);
	out.clip = mat_apply_depth_layer(camera.view_proj * world, camera.proj, bitcast<f32>(material.visibility.w));
	out.world_pos = world.xyz;
	out.world_normal = (pbr_lm.normal_matrix * vec4<f32>(in.normal, 0.0)).xyz;
	out.uv0 = in.uv0 * pbr_lm.tex_uv_transform.xy + pbr_lm.tex_uv_transform.zw;
	out.uv1 = in.uv1;
	return out;
}

@fragment
fn fs_main(in: PBRLightmapVertexOut, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {
	// Sample every map and compute screen-space derivatives in uniform control flow before any alpha-mask discard.
	let base_sample = textureSample(base_color_tex, base_color_samp, in.uv0);
	let mr_sample = textureSample(metallic_roughness_tex, metallic_roughness_samp, in.uv0);
	let norm_sample = textureSample(normal_tex, normal_samp, in.uv0);
	let occ_sample = textureSample(occlusion_tex, occlusion_samp, in.uv0);
	let emis_sample = textureSample(emissive_tex, emissive_samp, in.uv0);
	let lm_uv = in.uv1 * pbr_lm.uv_transform.xy + pbr_lm.uv_transform.zw;
	let lm_sample = textureSample(pbr_lightmap_tex, pbr_lightmap_samp, lm_uv);
	let dir_sample = textureSample(pbr_dir_lightmap_tex, pbr_lightmap_samp, lm_uv);
	let sm_sample = textureSample(pbr_shadowmask_tex, pbr_lightmap_samp, lm_uv);
	let dp1 = dpdx(in.world_pos);
	let dp2 = dpdy(in.world_pos);
	let duv1 = dpdx(in.uv0);
	let duv2 = dpdy(in.uv0);

	let base_color = material.base_color_factor * base_sample;
	if (material.flags.x > 0.5 && material.flags.x < 1.5 && base_color.a < material.params.w) {
		discard;
	}
	if (material.visibility.z > 0u && base_color.a <= mat_alpha_hash(in.clip.xy)) {
		discard;
	}
	let vis_dissolve = material.visibility.y & 65535u;
	if (vis_dissolve > 0u) {
		let vis_thresh = mat_visibility_dither(in.clip.xy);
		if ((material.visibility.y & 0x80000000u) != 0u) {
			if (vis_thresh < 1.0 - f32(65535u - vis_dissolve) / 65535.0) {
				discard;
			}
		} else if (1.0 - f32(vis_dissolve) / 65535.0 <= vis_thresh) {
			discard;
		}
	}

	var geom_n = vec3<f32>(0.0, 1.0, 0.0);
	if (dot(in.world_normal, in.world_normal) > 1e-12) {
		geom_n = normalize(in.world_normal);
	}
	if (material.flags.y > 0.5 && !front_facing) {
		geom_n = -geom_n;
	}

	var n = geom_n;
	if (material.flags.z > 0.5) {
		n = material_perturb_normal(geom_n, dp1, dp2, duv1, duv2, norm_sample.xyz, material.emissive_factor.w);
	}

	let metallic = clamp(material.params.x * mr_sample.b, 0.0, 1.0);
	let roughness = clamp(material.params.y * mr_sample.g, 0.045, 1.0);
	let occlusion = mix(1.0, occ_sample.r, material.params.z);

	var emissive = material.emissive_factor.rgb;
	if (material.flags.w > 0.5) {
		emissive = emissive * emis_sample.rgb;
	}

	var indirect_irradiance = lights.ambient.xyz;
	if (pbr_lm.lm_params.w > 0.5) {
		indirect_irradiance = pbr_decode_lightmap(lm_sample, pbr_lm.lm_params.x, pbr_lm.lm_params.z) * pbr_lm.lm_params.y;
	} else if (pbr_lm.ambient_fallback.w > 0.5) {
		indirect_irradiance = pbr_lm.ambient_fallback.rgb;
	}
	var dir_mod = 1.0;
	if (pbr_lm.lm_params.w > 0.5 && pbr_lm.dir_params.x > 0.5) {
		dir_mod = pbr_directional_lightmap_diffuse_mod(geom_n, n, dir_sample);
	}
	let indirect = (1.0 - metallic) * base_color.rgb * indirect_irradiance * (dir_mod * occlusion);

	let view_raw = camera.eye.xyz - in.world_pos * camera.eye.w;
	var view_dir = vec3<f32>(0.0, 0.0, 1.0);
	let view_len2 = dot(view_raw, view_raw);
	if (view_len2 > 1e-12) {
		view_dir = view_raw / sqrt(view_len2);
	}
	var dir_spec = vec3<f32>(0.0, 0.0, 0.0);
	if (pbr_lm.lm_params.w > 0.5 && pbr_lm.dir_params.x > 0.5 && pbr_lm.dir_params.y > 0.0) {
		dir_spec = pbr_directional_lightmap_specular(geom_n, n, view_dir, base_color.rgb, metallic, roughness, indirect_irradiance, dir_sample, pbr_lm.dir_params.y) * occlusion;
	}
	let direct = shade_pbr_direct_shadowmasked(in.world_pos, n, view_dir, base_color.rgb, metallic, roughness, material.visibility.x, 1.0, sm_sample);

	let lit = indirect + dir_spec + direct + emissive;
	var out_alpha = 1.0;
	if (material.flags.x > 1.5) {
		out_alpha = base_color.a;
	}
`

// PBRLightmapWGSL returns the complete portable WGSL shader module compiled by [NewPBRLightmapPipeline] for non-sRGB color targets. It combines:
//   - [CameraWGSL] at [CameraGroup] (group 0)
//   - [LightWGSL] at [LightGroup] (group 1) for dynamic directional, point, and spot lights
//   - [MaterialBindingsWGSL] shifted to [PBRLightmapMaterialGroup] (group 2) for [GPUMaterial] base color, metallic-roughness, normal, occlusion, and emissive maps on UV0
//   - [PBRLightmapBindingsWGSL] at [PBRLightmapGroup] (group 3) for the per-object transform and baked lightmap on UV1 * UVScale + UVOffset
//   - [LightmapVertexLayout] (40 bytes: position, normal, UV0, UV1)
//
// The decoded lightmap replaces the ambient / indirect diffuse term as (1 - metallic) * baseColor * decodedLightmap * intensity * occlusion while the [LightRig] dynamic lights supply the Cook-Torrance GGX direct term plus emissive, encoded with linear_to_srgb matching [LitPBRWGSL] and [LightmapWGSL].
func PBRLightmapWGSL() string {
	return CameraWGSL + LightWGSL + MaterialBindingsWGSLForGroup(PBRLightmapMaterialGroup) + PBRLightmapBindingsWGSL + pbrLightmapStagesHeadWGSL + `	return vec4<f32>(linear_to_srgb(lit), out_alpha);
}
`
}

// PBRLightmapLinearWGSL returns the linear-output variant of [PBRLightmapWGSL] that skips linear_to_srgb, compiled by [NewPBRLightmapPipeline] when [PBRLightmapPipelineOptions].LinearOutput is set or when ColorFormat is an sRGB target.
func PBRLightmapLinearWGSL() string {
	return CameraWGSL + LightWGSL + MaterialBindingsWGSLForGroup(PBRLightmapMaterialGroup) + PBRLightmapBindingsWGSL + pbrLightmapStagesHeadWGSL + `	return vec4<f32>(lit, out_alpha);
}
`
}

func pbrLightmapColoredStagesHeadWGSL() string {
	s := strings.Replace(pbrLightmapStagesHeadWGSL,
		"\t@location(3) uv1: vec2<f32>,\n}\n\nstruct PBRLightmapVertexOut {",
		"\t@location(3) uv1: vec2<f32>,\n\t@location(4) color: vec4<f32>,\n}\n\nstruct PBRLightmapVertexOut {",
		1)
	s = strings.Replace(s,
		"\t@location(3) uv1: vec2<f32>,\n}\n\n@vertex",
		"\t@location(3) uv1: vec2<f32>,\n\t@location(4) color: vec4<f32>,\n}\n\n@vertex",
		1)
	s = strings.Replace(s,
		"\tout.uv1 = in.uv1;\n\treturn out;",
		"\tout.uv1 = in.uv1;\n\tout.color = in.color;\n\treturn out;",
		1)
	s = strings.Replace(s,
		"let base_color = material.base_color_factor * base_sample;",
		"let base_color = material.base_color_factor * base_sample * in.color;",
		1)
	return s
}

// PBRLightmapColoredWGSL returns the vertex-colored variant of [PBRLightmapWGSL] taking [ColoredLightmapVertexLayout] (56 bytes, linear RGBA vertex color at @location(4)) and multiplying base_color by the vertex color before alpha-mask cutoff and shading.
func PBRLightmapColoredWGSL() string {
	return CameraWGSL + LightWGSL + MaterialBindingsWGSLForGroup(PBRLightmapMaterialGroup) + PBRLightmapBindingsWGSL + pbrLightmapColoredStagesHeadWGSL() + `	return vec4<f32>(linear_to_srgb(lit), out_alpha);
}
`
}

// PBRLightmapColoredLinearWGSL returns the linear-output variant of [PBRLightmapColoredWGSL] that skips linear_to_srgb.
func PBRLightmapColoredLinearWGSL() string {
	return CameraWGSL + LightWGSL + MaterialBindingsWGSLForGroup(PBRLightmapMaterialGroup) + PBRLightmapBindingsWGSL + pbrLightmapColoredStagesHeadWGSL() + `	return vec4<f32>(lit, out_alpha);
}
`
}

// PBRLightmap configures per-object transform, baked lightmap texture/sampler, encoding, intensity, RGBM range, shared-atlas UV transform, and fallback ambient irradiance for [NewGPUPBRLightmap] and [GPUPBRLightmap.Update].
type PBRLightmap struct {
	// Model transforms vertices from object space to world space; the zero matrix defaults to identity.
	Model math3d.Mat4
	// Lightmap is the baked irradiance texture sampled at UV1*UVTransform.Scale + UVTransform.Offset. When nil, a 1x1 fallback texture is bound and indirect irradiance falls back to AmbientFallback (if non-zero or UseAmbientFallback is true) or the scene [LightRig]'s ambient light.
	Lightmap *GPUTexture
	// LightmapSampler is an optional sampler for Lightmap; nil defaults to linear clamp-to-edge.
	LightmapSampler *GPUSampler
	// Encoding specifies how Lightmap texels are decoded to linear irradiance.
	Encoding LightmapEncoding
	// Intensity scales decoded lightmap irradiance. Zero means zero (no baked light); [DefaultPBRLightmap] sets 1.
	Intensity float32
	// RGBMMaxRange sets the HDR peak scale for [LightmapRGBM]. Zero defaults to [DefaultRGBMMaxRange] (8.0).
	RGBMMaxRange float32
	// UVTransform maps UV1 into a shared baked lightmap atlas (uv1 * Scale + Offset). Zero Scale defaults to {1, 1}.
	UVTransform UVTransform
	// TextureUVTransform scales and offsets UV0 before the material's textures are sampled (uv0 * Scale + Offset), such as a material file's uv block. Zero Scale defaults to {1, 1}.
	TextureUVTransform UVTransform
	// AmbientFallback overrides the scene [LightRig]'s ambient irradiance when Lightmap is nil (used whenever non-zero or UseAmbientFallback is true).
	AmbientFallback [3]float32
	// UseAmbientFallback forces AmbientFallback (even when zero) instead of the [LightRig]'s ambient when Lightmap is nil.
	UseAmbientFallback bool
	// DirectionalLightmap is an optional linear RGBA8Unorm L1 dominant-direction texture (RGB = unit direction * 0.5 + 0.5, A = coherence in [0, 1]) sampled at UV1*UVTransform.Scale + UVTransform.Offset. When nil, a neutral 1x1 fallback texture encoding zero coherence is bound.
	DirectionalLightmap *GPUTexture
	// DirectionalSpecular scales the optional coherence-weighted dominant-direction GGX specular lobe evaluated from DirectionalLightmap. Must be finite and non-negative; 0 defaults to 1.0 unless DisableDirectionalSpecular is set.
	DirectionalSpecular float32
	// DisableDirectionalSpecular turns off the dominant-direction GGX specular lobe even when DirectionalLightmap is set.
	DisableDirectionalSpecular bool
	// Shadowmask is an optional linear RGBA8Unorm 4-channel static shadow visibility texture (R/G/B/A in [0, 1]) for mixed lights. When nil, a 1x1 white fallback texture is bound.
	Shadowmask *GPUTexture
	// ShadowmaskChannels maps the R, G, B, and A channels of Shadowmask to active [LightRig] light slots.
	ShadowmaskChannels [MaxShadowmaskChannels]ShadowmaskChannel
	// DisableDynamicDirectionalShadow suppresses real-time directional / CSM shadow sampling on directional light 0 in composite lightmap pipelines (for example when the scene's directional shadow map belongs to a bake: static light omitted from the lightmap LightRig).
	DisableDynamicDirectionalShadow bool
}

// DefaultPBRLightmap returns a [PBRLightmap] with an identity model matrix, [LightmapLinear] encoding, unit intensity, default RGBM range, and identity atlas UV transform.
func DefaultPBRLightmap() PBRLightmap {
	return PBRLightmap{
		Model:        math3d.Mat4Identity(),
		Encoding:     LightmapLinear,
		Intensity:    1,
		RGBMMaxRange: DefaultRGBMMaxRange,
		UVTransform:  IdentityUVTransform(),
	}
}

// Validate checks that every numeric field, encoding, UV transform, and non-nil GPU handle on m is valid. Every error wraps [ErrInvalidLightmap].
func (m PBRLightmap) Validate() error {
	for i, f := range m.Model {
		if !finite(f) {
			return fmt.Errorf("%w: Model[%d] = %v is not finite", ErrInvalidLightmap, i, f)
		}
	}
	if !m.Encoding.Valid() {
		return fmt.Errorf("%w: unknown encoding %d", ErrInvalidLightmap, m.Encoding)
	}
	if !finite(m.Intensity) || m.Intensity < 0 {
		return fmt.Errorf("%w: Intensity %v must be finite and non-negative", ErrInvalidLightmap, m.Intensity)
	}
	if !finite(m.RGBMMaxRange) || m.RGBMMaxRange < 0 {
		return fmt.Errorf("%w: RGBMMaxRange %v must be finite and non-negative", ErrInvalidLightmap, m.RGBMMaxRange)
	}
	if err := m.UVTransform.Validate(); err != nil {
		return err
	}
	if err := m.TextureUVTransform.Validate(); err != nil {
		return err
	}
	for i, c := range m.AmbientFallback {
		if !finite(c) || c < 0 {
			return fmt.Errorf("%w: AmbientFallback[%d] = %v must be finite and non-negative", ErrInvalidLightmap, i, c)
		}
	}
	if m.Lightmap != nil {
		if !m.Lightmap.Valid() {
			return fmt.Errorf("%w: Lightmap texture is not valid", ErrInvalidLightmap)
		}
		if (m.Encoding == LightmapRGBM || m.Encoding == LightmapRGBD) && m.Lightmap.SRGB() {
			return fmt.Errorf("%w: %s lightmap texture must be uploaded with SRGB=false", ErrInvalidLightmap, m.Encoding)
		}
	}
	if m.LightmapSampler != nil && !m.LightmapSampler.Valid() {
		return fmt.Errorf("%w: LightmapSampler is not valid", ErrInvalidLightmap)
	}
	if !finite(m.DirectionalSpecular) || m.DirectionalSpecular < 0 {
		return fmt.Errorf("%w: DirectionalSpecular %v must be finite and non-negative", ErrInvalidLightmap, m.DirectionalSpecular)
	}
	if m.DirectionalLightmap != nil {
		if !m.DirectionalLightmap.Valid() {
			return fmt.Errorf("%w: DirectionalLightmap texture is not valid", ErrInvalidLightmap)
		}
		if m.DirectionalLightmap.SRGB() {
			return fmt.Errorf("%w: DirectionalLightmap texture must be uploaded with SRGB=false", ErrInvalidLightmap)
		}
	}
	if m.Shadowmask != nil {
		if !m.Shadowmask.Valid() {
			return fmt.Errorf("%w: Shadowmask texture is not valid", ErrInvalidLightmap)
		}
		if m.Shadowmask.SRGB() {
			return fmt.Errorf("%w: Shadowmask texture must be uploaded with SRGB=false", ErrInvalidLightmap)
		}
	}
	for i, ch := range m.ShadowmaskChannels {
		if err := ch.Validate(); err != nil {
			return fmt.Errorf("%w: ShadowmaskChannels[%d]: %w", ErrInvalidLightmap, i, err)
		}
	}
	return nil
}

// EncodeUniform writes m's [PBRLightmapUniformSize]-byte little-endian uniform block into dst, matching struct PBRLightmapUniform in [PBRLightmapBindingsWGSL], and returns dst[:PBRLightmapUniformSize]. It panics if len(dst) < PBRLightmapUniformSize.
func (m PBRLightmap) EncodeUniform(dst []byte) []byte {
	if len(dst) < PBRLightmapUniformSize {
		panic("render3d: PBRLightmap.EncodeUniform: dst shorter than PBRLightmapUniformSize")
	}
	dst = dst[:PBRLightmapUniformSize]
	off := 0
	put := func(f float32) {
		binary.LittleEndian.PutUint32(dst[off:], math.Float32bits(f))
		off += 4
	}
	model := m.Model
	if model == (math3d.Mat4{}) {
		model = math3d.Mat4Identity()
	}
	for _, f := range model {
		put(f)
	}
	nm4 := math3d.Mat4Identity()
	if nm, ok := math3d.NormalMatrix(model); ok {
		nm4 = math3d.Mat4{
			nm[0], nm[1], nm[2], 0,
			nm[3], nm[4], nm[5], 0,
			nm[6], nm[7], nm[8], 0,
			0, 0, 0, 1,
		}
	}
	for _, f := range nm4 {
		put(f)
	}

	uvt := m.UVTransform.Normalized()
	put(uvt.Scale[0])
	put(uvt.Scale[1])
	put(uvt.Offset[0])
	put(uvt.Offset[1])

	encMode := float32(m.Encoding)
	if m.Encoding == LightmapSRGB && m.Lightmap != nil && m.Lightmap.SRGB() {
		// Hardware sampler already decodes FormatRGBA8UnormSRGB to linear.
		encMode = float32(LightmapLinear)
	}
	rgbmRange := m.RGBMMaxRange
	if rgbmRange == 0 {
		rgbmRange = DefaultRGBMMaxRange
	}
	var hasLM float32
	if m.Lightmap != nil {
		hasLM = 1
	}
	put(encMode)
	put(m.Intensity)
	put(rgbmRange)
	put(hasLM)

	var useFallback float32
	if m.UseAmbientFallback || m.AmbientFallback != [3]float32{} {
		useFallback = 1
	}
	put(m.AmbientFallback[0])
	put(m.AmbientFallback[1])
	put(m.AmbientFallback[2])
	put(useFallback)

	tuv := m.TextureUVTransform.Normalized()
	put(tuv.Scale[0])
	put(tuv.Scale[1])
	put(tuv.Offset[0])
	put(tuv.Offset[1])

	var hasDir float32
	var dirSpecScale float32
	if m.DirectionalLightmap != nil {
		hasDir = 1
		if !m.DisableDirectionalSpecular {
			dirSpecScale = m.DirectionalSpecular
			if dirSpecScale == 0 {
				dirSpecScale = 1
			}
		}
	}
	var encodedSM [MaxShadowmaskChannels]uint32
	var hasSM float32
	if m.Shadowmask != nil {
		for i, ch := range m.ShadowmaskChannels {
			code := ch.Encode()
			encodedSM[i] = code
			if code != 0 {
				hasSM = 1
			}
		}
	}
	var disableDynDirShadow float32
	if m.DisableDynamicDirectionalShadow {
		disableDynDirShadow = 1
	}
	put(hasDir)
	put(dirSpecScale)
	put(hasSM)
	put(disableDynDirShadow)

	for _, code := range encodedSM {
		binary.LittleEndian.PutUint32(dst[off:], code)
		off += 4
	}
	return dst
}

// PBRLightmapBindGroupLayout creates the [PBRLightmapGroup] (@group(3)) bind group layout shared by every [GPUPBRLightmap]: a vertex+fragment uniform buffer at binding 0, a sampled 2D lightmap texture at binding 1, a sampler at binding 2, a directional lightmap texture at binding 7, and a shadowmask texture at binding 8.
func PBRLightmapBindGroupLayout(cx *core.Scope, dev *gpu.Device) (*gpu.BindGroupLayout, error) {
	return pbrLightmapBindGroupLayout(cx, dev, false)
}

func pbrLightmapBindGroupLayout(cx *core.Scope, dev *gpu.Device, retained bool) (*gpu.BindGroupLayout, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidLightmap)
	}
	var (
		layout *gpu.BindGroupLayout
		err    error
	)
	runInScope(cx, func() {
		layout, err = dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
			Label:    "render3d.pbr_lightmap",
			Retained: retained,
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: PBRLightmapUniformBinding, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform},
				{Binding: PBRLightmapTextureBinding, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: PBRLightmapSamplerBinding, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				{Binding: PBRLightmapDirectionalTextureBinding, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: PBRLightmapShadowmaskTextureBinding, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			},
		})
	})
	return layout, err
}

// PBRLightmapOptions configures [NewGPUPBRLightmap].
type PBRLightmapOptions struct {
	// Label names the uniform buffer, bind group layout, and bind group in GPU capture tools.
	Label string
	// SharedLayout reuses an existing [PBRLightmapGroup] bind group layout (from [PBRLightmapBindGroupLayout], another [GPUPBRLightmap.Layout], or [GLTFPBRLightmapSet.Layout]) instead of creating one per object.
	SharedLayout *gpu.BindGroupLayout
	// FallbackTexture is an optional 1x1 linear texture bound when [PBRLightmap.Lightmap] is nil so callers sharing one fallback do not allocate a new 1x1 texture per instance.
	FallbackTexture *GPUTexture
	// FallbackDirectionalTexture is an optional 1x1 linear RGBA8Unorm texture encoding neutral direction and zero coherence bound when [PBRLightmap.DirectionalLightmap] is nil.
	FallbackDirectionalTexture *GPUTexture
	// FallbackShadowmaskTexture is an optional 1x1 linear white RGBA8Unorm texture bound when [PBRLightmap.Shadowmask] is nil.
	FallbackShadowmaskTexture *GPUTexture
	// FallbackSampler is an optional clamp-to-edge sampler bound when [PBRLightmap.LightmapSampler] is nil.
	FallbackSampler *GPUSampler
	// Retained keeps CPU shadow copies of the uniform buffer and any owned fallback texture/sampler so NSGo restores them across a GPU device loss.
	Retained bool
}

// GPUPBRLightmap holds a scope-owned [PBRLightmap] uniform buffer and [PBRLightmapGroup] bind group wiring the per-object transform, atlas UV transform, lightmap encoding parameters, and baked lightmap, directional lightmap, and shadowmask textures/sampler.
type GPUPBRLightmap struct {
	dev                *gpu.Device
	buf                *gpu.Buffer
	bufTrackID         uint64
	layout             *gpu.BindGroupLayout
	ownedLayout        bool
	ownedTex           *GPUTexture
	ownedDirTex        *GPUTexture
	ownedShadowmaskTex *GPUTexture
	ownedSampler       *GPUSampler
	boundLMTex         *GPUTexture
	boundDirTex        *GPUTexture
	boundShadowmaskTex *GPUTexture
	boundSampler       *GPUSampler
	group              *gpu.BindGroup
	config             PBRLightmap
	scratch            [PBRLightmapUniformSize]byte
}

// NewGPUPBRLightmap validates lm and creates its uniform buffer, optional bind group layout, and [PBRLightmapGroup] bind group on dev, owned by cx. When lm.Lightmap, lm.DirectionalLightmap, lm.Shadowmask, or lm.LightmapSampler is nil, the matching fallback from opts is used or a retained-aware 1x1 linear fallback texture / linear-clamp sampler is created and owned by the returned handle.
func NewGPUPBRLightmap(cx *core.Scope, dev *gpu.Device, lm PBRLightmap, opts PBRLightmapOptions) (*GPUPBRLightmap, error) {
	if err := lm.Validate(); err != nil {
		return nil, err
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidLightmap)
	}
	if opts.SharedLayout != nil && !opts.SharedLayout.Valid() {
		return nil, fmt.Errorf("%w: shared lightmap bind group layout is not valid", ErrInvalidLightmap)
	}
	if opts.FallbackTexture != nil && !opts.FallbackTexture.Valid() {
		return nil, fmt.Errorf("%w: fallback lightmap texture is not valid", ErrInvalidLightmap)
	}
	if opts.FallbackDirectionalTexture != nil {
		if !opts.FallbackDirectionalTexture.Valid() {
			return nil, fmt.Errorf("%w: fallback directional lightmap texture is not valid", ErrInvalidLightmap)
		}
		if opts.FallbackDirectionalTexture.SRGB() {
			return nil, fmt.Errorf("%w: fallback directional lightmap texture must be linear (SRGB=false)", ErrInvalidLightmap)
		}
	}
	if opts.FallbackShadowmaskTexture != nil {
		if !opts.FallbackShadowmaskTexture.Valid() {
			return nil, fmt.Errorf("%w: fallback shadowmask texture is not valid", ErrInvalidLightmap)
		}
		if opts.FallbackShadowmaskTexture.SRGB() {
			return nil, fmt.Errorf("%w: fallback shadowmask texture must be linear (SRGB=false)", ErrInvalidLightmap)
		}
	}
	if opts.FallbackSampler != nil && !opts.FallbackSampler.Valid() {
		return nil, fmt.Errorf("%w: fallback lightmap sampler is not valid", ErrInvalidLightmap)
	}

	label := opts.Label
	if label == "" {
		label = "render3d.pbr_lightmap"
	}

	g := &GPUPBRLightmap{
		dev:    dev,
		config: lm,
	}
	cleanup := func(err error) (*GPUPBRLightmap, error) {
		_ = g.Close()
		return nil, err
	}

	lm.EncodeUniform(g.scratch[:])
	var err error
	runInScope(cx, func() {
		g.buf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
			Label:    label + ".uniforms",
			Size:     PBRLightmapUniformSize,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Data:     g.scratch[:],
			Retained: opts.Retained,
		})
		if err != nil {
			return
		}
		g.bufTrackID = trackGPUResource(cx, GPUResource{
			Label: label + ".uniforms",
			Kind:  GPUResourceBuffer,
			Bytes: g.buf.Size(),
			Owner: "pbr_lightmap",
		})
	})
	if err != nil {
		return cleanup(err)
	}

	if opts.SharedLayout != nil {
		g.layout = opts.SharedLayout
	} else {
		g.layout, err = pbrLightmapBindGroupLayout(cx, dev, opts.Retained)
		if err != nil {
			return cleanup(err)
		}
		g.ownedLayout = true
	}

	tex := lm.Lightmap
	if tex == nil {
		if opts.FallbackTexture != nil {
			tex = opts.FallbackTexture
		} else {
			runInScope(cx, func() {
				g.ownedTex, err = UploadTexturePixels(cx, dev, PixelBuffer{
					Width:  1,
					Height: 1,
					Format: gpu.FormatRGBA8Unorm,
					Pixels: []byte{255, 255, 255, 255},
				}, TextureUpload{
					Label:    label + ".fallback_white",
					Retained: opts.Retained,
				})
			})
			if err != nil {
				return cleanup(err)
			}
			tex = g.ownedTex
		}
	}

	dirTex := lm.DirectionalLightmap
	if dirTex == nil {
		if opts.FallbackDirectionalTexture != nil {
			dirTex = opts.FallbackDirectionalTexture
		} else {
			runInScope(cx, func() {
				g.ownedDirTex, err = UploadTexturePixels(cx, dev, PixelBuffer{
					Width:  1,
					Height: 1,
					Format: gpu.FormatRGBA8Unorm,
					Pixels: []byte{128, 255, 128, 0},
				}, TextureUpload{
					Label:    label + ".fallback_directional",
					Retained: opts.Retained,
				})
			})
			if err != nil {
				return cleanup(err)
			}
			dirTex = g.ownedDirTex
		}
	}

	smTex := lm.Shadowmask
	if smTex == nil {
		if opts.FallbackShadowmaskTexture != nil {
			smTex = opts.FallbackShadowmaskTexture
		} else {
			runInScope(cx, func() {
				g.ownedShadowmaskTex, err = UploadTexturePixels(cx, dev, PixelBuffer{
					Width:  1,
					Height: 1,
					Format: gpu.FormatRGBA8Unorm,
					Pixels: []byte{255, 255, 255, 255},
				}, TextureUpload{
					Label:    label + ".fallback_shadowmask",
					Retained: opts.Retained,
				})
			})
			if err != nil {
				return cleanup(err)
			}
			smTex = g.ownedShadowmaskTex
		}
	}

	samp := lm.LightmapSampler
	if samp == nil {
		if opts.FallbackSampler != nil {
			samp = opts.FallbackSampler
		} else {
			sopts := SamplerLinearClamp()
			sopts.Label = label + ".fallback_sampler"
			sopts.Retained = opts.Retained
			runInScope(cx, func() {
				g.ownedSampler, err = NewGPUSampler(cx, dev, sopts)
			})
			if err != nil {
				return cleanup(err)
			}
			samp = g.ownedSampler
		}
	}

	g.boundLMTex = tex
	g.boundDirTex = dirTex
	g.boundShadowmaskTex = smTex
	g.boundSampler = samp

	runInScope(cx, func() {
		g.group, err = dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
			Label:  label,
			Layout: g.layout,
			Entries: []gpu.BindGroupEntry{
				{Binding: PBRLightmapUniformBinding, Buffer: g.buf, Size: PBRLightmapUniformSize},
				{Binding: PBRLightmapTextureBinding, Texture: tex.Texture()},
				{Binding: PBRLightmapSamplerBinding, Sampler: samp.Sampler()},
				{Binding: PBRLightmapDirectionalTextureBinding, Texture: dirTex.Texture()},
				{Binding: PBRLightmapShadowmaskTextureBinding, Texture: smTex.Texture()},
			},
		})
	})
	if err != nil {
		return cleanup(err)
	}
	return g, nil
}

// Update validates lm and writes its updated uniform parameters (model matrix, UV transform, encoding, intensity, RGBM range, ambient fallback, directional specular scale, and shadowmask channel bindings) into g's uniform buffer without reallocating the bind group. Lightmap, DirectionalLightmap, Shadowmask, and LightmapSampler pointers must match those g was created with. Pass the active [*gpu.Device] (or nil to reuse the stored device) so retained handles continue updating cleanly after a device loss and restore.
func (g *GPUPBRLightmap) Update(dev *gpu.Device, lm PBRLightmap) error {
	if !g.Valid() {
		return fmt.Errorf("%w: lightmap is not valid", ErrInvalidLightmap)
	}
	if err := lm.Validate(); err != nil {
		return err
	}
	if lm.Lightmap != g.config.Lightmap ||
		lm.LightmapSampler != g.config.LightmapSampler ||
		lm.DirectionalLightmap != g.config.DirectionalLightmap ||
		lm.Shadowmask != g.config.Shadowmask {
		return fmt.Errorf("%w: Update cannot change Lightmap, DirectionalLightmap, Shadowmask, or LightmapSampler bindings; create a new GPUPBRLightmap", ErrInvalidLightmap)
	}
	target := dev
	if target == nil {
		target = g.dev
	} else {
		g.dev = dev
	}
	if target == nil || target.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	target.WriteBuffer(g.buf, 0, lm.EncodeUniform(g.scratch[:]))
	g.config = lm
	return nil
}

// SetModel updates only the object-to-world Model matrix (and derived normal matrix) of g.
func (g *GPUPBRLightmap) SetModel(dev *gpu.Device, model math3d.Mat4) error {
	if g == nil {
		return fmt.Errorf("%w: lightmap is not valid", ErrInvalidLightmap)
	}
	next := g.config
	next.Model = model
	return g.Update(dev, next)
}

// DirectionalTexture returns the bound linear directional lightmap [*GPUTexture] (including the neutral fallback when none was configured), or nil for a nil receiver.
func (g *GPUPBRLightmap) DirectionalTexture() *GPUTexture {
	if g == nil {
		return nil
	}
	return g.boundDirTex
}

// ShadowmaskTexture returns the bound linear shadowmask [*GPUTexture] (including the white fallback when none was configured), or nil for a nil receiver.
func (g *GPUPBRLightmap) ShadowmaskTexture() *GPUTexture {
	if g == nil {
		return nil
	}
	return g.boundShadowmaskTex
}

// LightmapTexture returns the bound primary baked lightmap [*GPUTexture] (including the white fallback when none was configured), or nil for a nil receiver.
func (g *GPUPBRLightmap) LightmapTexture() *GPUTexture {
	if g == nil {
		return nil
	}
	return g.boundLMTex
}

// LightmapSampler returns the bound lightmap [*GPUSampler] (including the fallback clamp sampler), or nil for a nil receiver.
func (g *GPUPBRLightmap) LightmapSampler() *GPUSampler {
	if g == nil {
		return nil
	}
	return g.boundSampler
}

// Bind binds g at [PBRLightmapGroup] (group 3) on pass. It records nothing when g is not valid.
func (g *GPUPBRLightmap) Bind(pass *gpu.RenderPass) {
	g.BindAt(pass, PBRLightmapGroup)
}

// BindAt binds g at the specified bind group slot on pass. It records nothing when g is not valid.
func (g *GPUPBRLightmap) BindAt(pass *gpu.RenderPass, group uint32) {
	if !g.Valid() || pass == nil {
		return
	}
	pass.SetBindGroup(group, g.group)
}

// BindGroup returns the underlying [*gpu.BindGroup], or nil for a nil receiver.
func (g *GPUPBRLightmap) BindGroup() *gpu.BindGroup {
	if g == nil {
		return nil
	}
	return g.group
}

// Layout returns the [PBRLightmapGroup] [*gpu.BindGroupLayout], or nil for a nil receiver.
func (g *GPUPBRLightmap) Layout() *gpu.BindGroupLayout {
	if g == nil {
		return nil
	}
	return g.layout
}

// UniformBuffer returns the underlying uniform [*gpu.Buffer], or nil for a nil receiver.
func (g *GPUPBRLightmap) UniformBuffer() *gpu.Buffer {
	if g == nil {
		return nil
	}
	return g.buf
}

// Config returns the latest [PBRLightmap] parameters uploaded to g.
func (g *GPUPBRLightmap) Config() PBRLightmap {
	if g == nil {
		return PBRLightmap{}
	}
	return g.config
}

// ByteSize returns the GPU memory held by g's uniform buffer and any owned fallback textures.
func (g *GPUPBRLightmap) ByteSize() uint64 {
	if g == nil {
		return 0
	}
	var total uint64
	if g.buf != nil {
		total += g.buf.Size()
	}
	if g.ownedTex != nil {
		total += g.ownedTex.ByteSize()
	}
	if g.ownedDirTex != nil {
		total += g.ownedDirTex.ByteSize()
	}
	if g.ownedShadowmaskTex != nil {
		total += g.ownedShadowmaskTex.ByteSize()
	}
	return total
}

// Valid reports whether g's uniform buffer, layout, and bind group are open on a live device.
func (g *GPUPBRLightmap) Valid() bool {
	if g == nil || g.buf == nil || !g.buf.Valid() || g.layout == nil || !g.layout.Valid() || g.group == nil || !g.group.Valid() {
		return false
	}
	if g.ownedTex != nil && !g.ownedTex.Valid() {
		return false
	}
	if g.ownedDirTex != nil && !g.ownedDirTex.Valid() {
		return false
	}
	if g.ownedShadowmaskTex != nil && !g.ownedShadowmaskTex.Valid() {
		return false
	}
	if g.ownedSampler != nil && !g.ownedSampler.Valid() {
		return false
	}
	return true
}

// Close releases g's bind group, uniform buffer, and any owned fallback resources. It is nil-safe and safe to call more than once.
func (g *GPUPBRLightmap) Close() error {
	if g == nil {
		return nil
	}
	if g.bufTrackID != 0 {
		untrackGPUResource(g.bufTrackID)
		g.bufTrackID = 0
	}
	var err error
	if g.group != nil {
		err = errors.Join(err, g.group.Close())
	}
	if g.ownedSampler != nil {
		err = errors.Join(err, g.ownedSampler.Close())
	}
	if g.ownedShadowmaskTex != nil {
		err = errors.Join(err, g.ownedShadowmaskTex.Close())
	}
	if g.ownedDirTex != nil {
		err = errors.Join(err, g.ownedDirTex.Close())
	}
	if g.ownedTex != nil {
		err = errors.Join(err, g.ownedTex.Close())
	}
	if g.ownedLayout && g.layout != nil {
		err = errors.Join(err, g.layout.Close())
	}
	if g.buf != nil {
		err = errors.Join(err, g.buf.Close())
	}
	return err
}

// PBRLightmapPipelineOptions configures [NewPBRLightmapPipeline].
type PBRLightmapPipelineOptions struct {
	// Label names the pipeline in GPU capture tools.
	Label string
	// ColorFormat sets the color attachment format; [gpu.FormatUndefined] defaults to dev.SurfaceFormat() (or [gpu.FormatRGBA8Unorm] if undefined).
	ColorFormat gpu.TextureFormat
	// DepthFormat enables depth testing (and depth writes for opaque and alpha-mask modes) when non-zero.
	DepthFormat gpu.TextureFormat
	// AlphaMode selects blending and depth-write state: [AlphaOpaque] and [AlphaMask] write depth without color blending; [AlphaBlend] uses straight alpha blending ([gpu.BlendAlpha]) with depth writes disabled.
	AlphaMode AlphaMode
	// DoubleSided disables back-face culling ([gpu.CullNone]); when false, back faces are culled ([gpu.CullBack]).
	DoubleSided bool
	// CullFront culls front faces instead ([gpu.CullFront]), whatever DoubleSided is.
	CullFront bool
	// DepthWrite, when non-nil, turns depth writes on or off instead of AlphaMode.
	DepthWrite *bool
	// NoDepthTest draws without testing depth ([gpu.CompareAlways]).
	NoDepthTest bool
	// ReversedZ selects reversed [1, 0] depth comparison ([gpu.CompareGreater]) instead of standard [0, 1] ([gpu.CompareLess]).
	ReversedZ bool
	// Mirrored makes clockwise triangles the front faces ([gpu.FrontCW]), for drawing a model whose transform has a negative determinant (mirrored by a negative scale), which reverses the winding of every triangle.
	Mirrored bool
	// VertexColors selects [ColoredLightmapVertexLayout] (56-byte stride with linear RGBA vertex color at @location(4)) and compiles [PBRLightmapColoredWGSL] (or [PBRLightmapColoredLinearWGSL]), multiplying base_color by the vertex color before alpha-mask cutoff and shading.
	VertexColors bool
	// LinearOutput skips the shader's final linear_to_srgb encode and writes unclamped linear radiance, for drawing into an [HDRTarget] resolved by [ToneMapPass]. When ColorFormat is an sRGB format, linear output is selected automatically so the hardware does not encode twice.
	LinearOutput bool
	// Retained keeps the compiled pipeline across a GPU device loss.
	Retained bool
	// SampleCount is the MSAA sample count of the pass the pipeline draws in: 0 or 1 for a single-sampled target, 4 for a 4x multisampled one (see [ClampSampleCount]).
	SampleCount int
}

// NewPBRLightmapPipeline compiles [PBRLightmapWGSL] (or [PBRLightmapLinearWGSL] when LinearOutput is true or ColorFormat is sRGB) and creates a render pipeline taking [LightmapVertexLayout] vertices at slot 0 with:
//   - camLayout at [CameraGroup] (group 0)
//   - lightLayout ([GPULightBuffer.Layout]) at [LightGroup] (group 1)
//   - matLayout ([MaterialDefaults.Layout]) at [PBRLightmapMaterialGroup] (group 2)
//   - lmLayout ([PBRLightmapBindGroupLayout] / [GPUPBRLightmap.Layout] / [GLTFPBRLightmapSet.Layout]) at [PBRLightmapGroup] (group 3)
func NewPBRLightmapPipeline(
	cx *core.Scope,
	dev *gpu.Device,
	camLayout, lightLayout, matLayout, lmLayout *gpu.BindGroupLayout,
	opts PBRLightmapPipelineOptions,
) (*gpu.Pipeline, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidLightmap)
	}
	if camLayout == nil || !camLayout.Valid() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid camera bind group layout"}
	}
	if lightLayout == nil || !lightLayout.Valid() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid light bind group layout"}
	}
	if matLayout == nil || !matLayout.Valid() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid material bind group layout"}
	}
	if lmLayout == nil || !lmLayout.Valid() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid PBR lightmap bind group layout"}
	}
	if !validAlphaMode(opts.AlphaMode) {
		return nil, fmt.Errorf("%w: invalid AlphaMode %d", ErrInvalidMaterial, opts.AlphaMode)
	}

	colorFmt := opts.ColorFormat
	if colorFmt == gpu.FormatUndefined {
		colorFmt = dev.SurfaceFormat()
		if colorFmt == gpu.FormatUndefined {
			colorFmt = gpu.FormatRGBA8Unorm
		}
	}
	linear := opts.LinearOutput || colorFmt.IsSRGB()
	var src string
	vertexLayout := LightmapVertexLayout()
	switch {
	case opts.VertexColors && linear:
		src = PBRLightmapColoredLinearWGSL()
		vertexLayout = ColoredLightmapVertexLayout()
	case opts.VertexColors:
		src = PBRLightmapColoredWGSL()
		vertexLayout = ColoredLightmapVertexLayout()
	case linear:
		src = PBRLightmapLinearWGSL()
	default:
		src = PBRLightmapWGSL()
	}
	mod, err := compileCachedWGSL(src)
	if err != nil {
		return nil, fmt.Errorf("render3d: compile PBR lightmap shader: %w", err)
	}

	target := gpu.ColorTargetState{Format: colorFmt, WriteMask: gpu.ColorWriteAll}
	if opts.AlphaMode == AlphaBlend {
		target.Blend = gpu.BlendAlpha()
	}
	cull := gpu.CullBack
	if opts.CullFront {
		cull = gpu.CullFront
	} else if opts.DoubleSided {
		cull = gpu.CullNone
	}
	frontFace := gpu.FrontCCW
	if opts.Mirrored {
		frontFace = gpu.FrontCW
	}
	label := opts.Label
	if label == "" {
		label = "render3d.pbr_lightmap." + opts.AlphaMode.String()
		if opts.VertexColors {
			label += ".colored"
		}
		if opts.LinearOutput {
			label += ".linear"
		}
	}
	layouts := []*gpu.BindGroupLayout{
		CameraGroup:              camLayout,
		LightGroup:               lightLayout,
		PBRLightmapMaterialGroup: matLayout,
		PBRLightmapGroup:         lmLayout,
	}
	desc := gpu.PipelineDesc{
		Label:         label,
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Layouts:       layouts,
		VertexBuffers: []gpu.VertexBufferLayout{vertexLayout},
		Primitive: gpu.PrimitiveState{
			Topology:  gpu.TopologyTriangleList,
			FrontFace: frontFace,
			CullMode:  cull,
		},
		Targets:     []gpu.ColorTargetState{target},
		SampleCount: max(opts.SampleCount, 1),
		Retained:    opts.Retained,
	}
	if opts.DepthFormat != gpu.FormatUndefined {
		depthCompare := gpu.CompareLess
		if opts.ReversedZ {
			depthCompare = gpu.CompareGreater
		}
		desc.DepthStencil = &gpu.DepthStencilState{
			Format:       opts.DepthFormat,
			DepthWrite:   opts.AlphaMode != AlphaBlend,
			DepthCompare: depthCompare,
		}
		if opts.DepthWrite != nil {
			desc.DepthStencil.DepthWrite = *opts.DepthWrite
		}
		if opts.NoDepthTest {
			desc.DepthStencil.DepthCompare = gpu.CompareAlways
		}
	}
	var pipe *gpu.Pipeline
	runInScope(cx, func() {
		pipe, err = dev.CreatePipeline(cx, desc)
		if err == nil && cx != nil {
			trackRawGPUPipeline(cx, label, "pbr_lightmap")
		}
	})
	return pipe, err
}

// PBRLightmapEvalInput provides per-fragment inputs to [EvaluatePBRLightmap], the pure-Go CPU reference evaluator matching [PBRLightmapWGSL].
type PBRLightmapEvalInput struct {
	Material Material

	BaseColorSample            [4]float32
	HasBaseColorSample         bool
	MetallicSample             float32 // glTF metallic-roughness texture B channel
	RoughnessSample            float32 // glTF metallic-roughness texture G channel
	HasMetallicRoughnessSample bool
	NormalSample               [3]float32 // UNORM [0, 1] tangent-space normal sample
	HasNormalSample            bool
	OcclusionSample            float32 // glTF occlusion texture R channel
	HasOcclusionSample         bool
	EmissiveSample             [3]float32 // linear RGB emissive texture sample
	HasEmissiveSample          bool

	// Lightmap inputs. When HasLightmap is true, LightmapSample is decoded using Encoding, RGBMMaxRange, and Intensity and replaces Rig.Ambient.
	HasLightmap        bool
	LightmapSample     [4]float32
	LightmapSRGB       bool // true when the lightmap texture was uploaded as FormatRGBA8UnormSRGB (hardware already decoded sRGB)
	Encoding           LightmapEncoding
	Intensity          float32
	RGBMMaxRange       float32
	AmbientFallback    [3]float32
	UseAmbientFallback bool

	// Optional directional lightmap inputs (linear RGBA8Unorm: RGB = unit dir * 0.5 + 0.5, A = coherence in [0, 1]).
	HasDirectionalLightmap     bool
	DirectionalSample          [4]float32
	DirectionalSpecular        float32
	DisableDirectionalSpecular bool

	// Optional baked shadowmask and real-time directional shadow visibility inputs.
	HasShadowmask                  bool
	ShadowmaskSample               [4]float32
	ShadowmaskChannels             [MaxShadowmaskChannels]ShadowmaskChannel
	HasDirectionalShadowVisibility bool
	DirectionalShadowVisibility    float32

	WorldPos    math3d.Vec3
	Normal      math3d.Vec3 // geometric world-space normal
	Tangent     math3d.Vec3 // optional world-space tangent (+U); derived from Normal when zero
	Bitangent   math3d.Vec3 // optional world-space bitangent (+Y normal map / -V); derived from Normal x Tangent when zero
	ViewDir     math3d.Vec3 // vector from surface toward camera
	FrontFacing bool        // true for front-facing fragments; flips Normal when false and Material.DoubleSided is true
	Rig         LightRig
}

// PBRLightmapEvalResult holds the CPU reference shading output produced by [EvaluatePBRLightmap].
type PBRLightmapEvalResult struct {
	Linear              math3d.Vec4 // unclamped linear RGBA radiance matching [PBRLightmapLinearWGSL]
	SRGB                math3d.Vec4 // IEC 61966-2-1 sRGB-encoded RGBA matching [PBRLightmapWGSL]
	Indirect            math3d.Vec3 // baked lightmap (or ambient fallback) diffuse contribution
	DirectionalSpecular math3d.Vec3 // coherence-weighted dominant-direction GGX specular contribution
	Direct              math3d.Vec3 // dynamic [LightRig] Cook-Torrance GGX direct contribution
	Emissive            math3d.Vec3 // emissive contribution
	Normal              math3d.Vec3 // final world-space shading normal after normal mapping
	Metallic            float32     // effective clamped metallic in [0, 1]
	Roughness           float32     // effective clamped roughness in [0.045, 1]
	Discarded           bool        // true when AlphaMode == AlphaMask and effective alpha < AlphaCutoff
}

// DecodeLightmapSample decodes a sampled RGBA lightmap texel into linear HDR RGB irradiance using the exact same rules as [LightmapWGSL] and [PBRLightmapWGSL]. Set hardwareSRGB true when encoding is [LightmapSRGB] and the GPU texture format already decoded sRGB on sample.
func DecodeLightmapSample(sample [4]float32, encoding LightmapEncoding, rgbmMaxRange float32, hardwareSRGB bool) math3d.Vec3 {
	if encoding == LightmapSRGB && hardwareSRGB {
		encoding = LightmapLinear
	}
	switch encoding {
	case LightmapLinear:
		return math3d.Vec3{X: sample[0], Y: sample[1], Z: sample[2]}
	case LightmapSRGB:
		return math3d.Vec3{
			X: SRGBToLinearChannel(sample[0]),
			Y: SRGBToLinearChannel(sample[1]),
			Z: SRGBToLinearChannel(sample[2]),
		}
	case LightmapRGBM:
		if rgbmMaxRange <= 0 || !finite(rgbmMaxRange) {
			rgbmMaxRange = DefaultRGBMMaxRange
		}
		scale := sample[3] * rgbmMaxRange
		return math3d.Vec3{
			X: sample[0] * scale,
			Y: sample[1] * scale,
			Z: sample[2] * scale,
		}
	case LightmapRGBD:
		d := sample[3]
		if d < 1.0/255.0 {
			d = 1.0 / 255.0
		}
		invD := 1.0 / d
		return math3d.Vec3{
			X: sample[0] * invD,
			Y: sample[1] * invD,
			Z: sample[2] * invD,
		}
	default:
		return math3d.Vec3{X: sample[0], Y: sample[1], Z: sample[2]}
	}
}

// EvaluatePBRLightmap evaluates the lightmapped glTF 2.0 metallic-roughness PBR shading model on the CPU, matching [PBRLightmapWGSL] and [PBRLightmapLinearWGSL].
func EvaluatePBRLightmap(in PBRLightmapEvalInput) PBRLightmapEvalResult {
	m := in.Material
	baseSample := [4]float32{1, 1, 1, 1}
	if in.HasBaseColorSample {
		baseSample = in.BaseColorSample
	}
	baseColor := math3d.Vec3{
		X: m.BaseColorFactor[0] * baseSample[0],
		Y: m.BaseColorFactor[1] * baseSample[1],
		Z: m.BaseColorFactor[2] * baseSample[2],
	}
	baseAlpha := m.BaseColorFactor[3] * baseSample[3]

	if m.AlphaMode == AlphaMask && baseAlpha < m.AlphaCutoff {
		return PBRLightmapEvalResult{Discarded: true}
	}

	geomN := math3d.Vec3{Y: 1}
	if in.Normal.LenSq() > 1e-12 {
		geomN = in.Normal.Norm()
	}
	if m.DoubleSided && !in.FrontFacing {
		geomN = geomN.Neg()
	}

	n := geomN
	if in.HasNormalSample || m.NormalTexture != nil {
		normSample := [3]float32{0.5, 0.5, 1}
		if in.HasNormalSample {
			normSample = in.NormalSample
		}
		tVec, bVec := resolveTangentBasis(geomN, in.Tangent, in.Bitangent)
		nx := (normSample[0]*2 - 1) * m.NormalScale
		ny := (normSample[1]*2 - 1) * m.NormalScale
		nz := normSample[2]*2 - 1
		nTS := math3d.Vec3{X: nx, Y: ny, Z: nz}.Norm()
		n = tVec.Scale(nTS.X).Add(bVec.Scale(nTS.Y)).Add(geomN.Scale(nTS.Z)).Norm()
	}

	metSample, roughSample := float32(1), float32(1)
	if in.HasMetallicRoughnessSample {
		metSample = in.MetallicSample
		roughSample = in.RoughnessSample
	}
	metallic := clampF32(m.MetallicFactor*metSample, 0, 1)
	roughness := clampF32(m.RoughnessFactor*roughSample, minPBRRoughness, 1)

	occSample := float32(1)
	if in.HasOcclusionSample {
		occSample = in.OcclusionSample
	}
	occlusion := 1*(1-m.OcclusionStrength) + occSample*m.OcclusionStrength

	emissive := math3d.Vec3{X: m.EmissiveFactor[0], Y: m.EmissiveFactor[1], Z: m.EmissiveFactor[2]}
	if in.HasEmissiveSample {
		emissive = math3d.Vec3{
			X: emissive.X * in.EmissiveSample[0],
			Y: emissive.Y * in.EmissiveSample[1],
			Z: emissive.Z * in.EmissiveSample[2],
		}
	}

	var indirectIrradiance math3d.Vec3
	if in.HasLightmap {
		decoded := DecodeLightmapSample(in.LightmapSample, in.Encoding, in.RGBMMaxRange, in.LightmapSRGB)
		indirectIrradiance = decoded.Scale(in.Intensity)
	} else if in.UseAmbientFallback || in.AmbientFallback != [3]float32{} {
		indirectIrradiance = math3d.Vec3{
			X: in.AmbientFallback[0],
			Y: in.AmbientFallback[1],
			Z: in.AmbientFallback[2],
		}
	} else {
		indirectIrradiance = in.Rig.Ambient.Color.Scale(in.Rig.Ambient.Intensity)
	}

	dirMod := float32(1)
	var dirSpec math3d.Vec3
	viewDir := math3d.Vec3{Z: 1}
	if in.ViewDir.LenSq() > 1e-12 {
		viewDir = in.ViewDir.Norm()
	}
	if in.HasLightmap && in.HasDirectionalLightmap {
		coherence := clampF32(in.DirectionalSample[3], 0, 1)
		if coherence > 1e-4 {
			rawDir := math3d.Vec3{
				X: in.DirectionalSample[0]*2 - 1,
				Y: in.DirectionalSample[1]*2 - 1,
				Z: in.DirectionalSample[2]*2 - 1,
			}
			domDir := geomN
			if rawDir.LenSq() > 1e-6 {
				domDir = rawDir.Norm()
			}
			hlN := clampF32(n.Dot(domDir)*0.5+0.5, 0, 1)
			hlG := max(clampF32(geomN.Dot(domDir)*0.5+0.5, 0, 1), 0.125)
			ratio := clampF32(hlN/hlG, 0, 2)
			dirMod = 1*(1-coherence) + ratio*coherence

			specScale := float32(0)
			if !in.DisableDirectionalSpecular {
				specScale = in.DirectionalSpecular
				if specScale == 0 {
					specScale = 1
				}
			}
			if specScale > 0 {
				ndotl := max(n.Dot(domDir), 0)
				if ndotl > 0 {
					geomNdotL := max(geomN.Dot(domDir), 0.25)
					rad := indirectIrradiance.Scale(float32(math.Pi) * coherence * specScale / geomNdotL)
					spec := pbrSpecularBRDFCPU(n, viewDir, domDir, baseColor, metallic, roughness)
					dirSpec = math3d.Vec3{
						X: spec.X * rad.X * ndotl * occlusion,
						Y: spec.Y * rad.Y * ndotl * occlusion,
						Z: spec.Z * rad.Z * ndotl * occlusion,
					}
				}
			}
		}
	}

	diffuseScale := (1 - metallic) * dirMod * occlusion
	indirect := math3d.Vec3{
		X: baseColor.X * indirectIrradiance.X * diffuseScale,
		Y: baseColor.Y * indirectIrradiance.Y * diffuseScale,
		Z: baseColor.Z * indirectIrradiance.Z * diffuseScale,
	}

	directRig := in.Rig
	directRig.Ambient = AmbientLight{}
	rtDir0Vis := float32(1)
	if in.HasDirectionalShadowVisibility {
		rtDir0Vis = clampF32(in.DirectionalShadowVisibility, 0, 1)
	}
	shadowmaskVis := func(kind ShadowmaskLightKind, idx int) float32 {
		vis := float32(1)
		if in.HasShadowmask {
			target := ShadowmaskChannel{Kind: kind, Index: idx}.Encode()
			for c, ch := range in.ShadowmaskChannels {
				if target != 0 && ch.Encode() == target {
					vis = min(vis, clampF32(in.ShadowmaskSample[c], 0, 1))
				}
			}
		}
		if kind == ShadowmaskDirectional && idx == 0 {
			vis = min(rtDir0Vis, vis)
		}
		return vis
	}
	if in.HasShadowmask || in.HasDirectionalShadowVisibility {
		if len(directRig.Directional) > 0 {
			dirs := make([]DirectionalLight, len(directRig.Directional))
			copy(dirs, directRig.Directional)
			for i := range dirs {
				dirs[i].Intensity *= shadowmaskVis(ShadowmaskDirectional, i)
			}
			directRig.Directional = dirs
		}
		if len(directRig.Point) > 0 {
			pts := make([]PointLight, len(directRig.Point))
			copy(pts, directRig.Point)
			for i := range pts {
				pts[i].Intensity *= shadowmaskVis(ShadowmaskPoint, i)
			}
			directRig.Point = pts
		}
		if len(directRig.Spot) > 0 {
			spots := make([]SpotLight, len(directRig.Spot))
			copy(spots, directRig.Spot)
			for i := range spots {
				spots[i].Intensity *= shadowmaskVis(ShadowmaskSpot, i)
			}
			directRig.Spot = spots
		}
	}
	direct := ShadePoint(in.WorldPos, n, viewDir, PBRMaterial{
		BaseColor: baseColor,
		Metallic:  metallic,
		Roughness: roughness,
	}, directRig)

	linearRGB := indirect.Add(dirSpec).Add(direct).Add(emissive)
	srgbRGB := LinearToSRGB(linearRGB)

	outAlpha := float32(1)
	if m.AlphaMode == AlphaBlend {
		outAlpha = baseAlpha
	}
	return PBRLightmapEvalResult{
		Linear:              math3d.Vec4{X: linearRGB.X, Y: linearRGB.Y, Z: linearRGB.Z, W: outAlpha},
		SRGB:                math3d.Vec4{X: srgbRGB.X, Y: srgbRGB.Y, Z: srgbRGB.Z, W: outAlpha},
		Indirect:            indirect,
		DirectionalSpecular: dirSpec,
		Direct:              direct,
		Emissive:            emissive,
		Normal:              n,
		Metallic:            metallic,
		Roughness:           roughness,
	}
}

func pbrSpecularBRDFCPU(n, v, l, baseColor math3d.Vec3, metallic, roughness float32) math3d.Vec3 {
	ndotl := n.Dot(l)
	ndotvRaw := n.Dot(v)
	if ndotl <= 0 || ndotvRaw <= 0 {
		return math3d.Vec3{}
	}
	ndotv := max(ndotvRaw, 1e-4)
	m := clampF32(metallic, 0, 1)
	r := clampF32(roughness, minPBRRoughness, 1)
	a := r * r
	a2 := a * a
	f0 := math3d.Vec3{
		X: 0.04*(1-m) + baseColor.X*m,
		Y: 0.04*(1-m) + baseColor.Y*m,
		Z: 0.04*(1-m) + baseColor.Z*m,
	}
	hRaw := v.Add(l)
	hLen2 := hRaw.LenSq()
	if hLen2 <= 1e-8 {
		return math3d.Vec3{}
	}
	h := hRaw.Scale(1 / float32(math.Sqrt(float64(hLen2))))
	ndoth := max(n.Dot(h), 0)
	vdoth := max(v.Dot(h), 0)

	denom := ndoth*ndoth*(a2-1) + 1
	d := a2 / (float32(math.Pi) * denom * denom)

	gv := ndotl * float32(math.Sqrt(float64(max(ndotv*ndotv*(1-a2)+a2, 0))))
	gl := ndotv * float32(math.Sqrt(float64(max(ndotl*ndotl*(1-a2)+a2, 0))))
	vis := 0.5 / max(gv+gl, 1e-6)

	t := clampF32(1-vdoth, 0, 1)
	t5 := t * t * t * t * t
	f := math3d.Vec3{
		X: f0.X + (1-f0.X)*t5,
		Y: f0.Y + (1-f0.Y)*t5,
		Z: f0.Z + (1-f0.Z)*t5,
	}
	return f.Scale(d * vis)
}

// LightmapMeshFromGLTF builds a 40-byte dual-UV [LightmapMesh] from a glTF primitive, extracting the material's lightmap UV channel (TEXCOORD_1 or explicit texCoord from MOZ_lightmap / EXT_lightmap / extras.lightmap, falling back cleanly to TEXCOORD_0 when TEXCOORD_1 is absent).
func LightmapMeshFromGLTF(doc *gltf.Document, prim gltf.Primitive) (LightmapMesh, error) {
	if doc == nil {
		return LightmapMesh{}, fmt.Errorf("%w: nil glTF document", ErrInvalidLightmap)
	}
	var lmRef *gltf.LightmapRef
	if prim.Material >= 0 && prim.Material < len(doc.Materials) {
		var err error
		lmRef, err = doc.MaterialLightmap(prim.Material)
		if err != nil {
			return LightmapMesh{}, fmt.Errorf("%w: %w", ErrInvalidLightmap, err)
		}
	}
	var uv1 []math3d.Vec2
	if lmRef != nil {
		var err error
		uv1, _, err = doc.LightmapTexCoords(prim, lmRef)
		if err != nil {
			return LightmapMesh{}, fmt.Errorf("%w: %w", ErrInvalidLightmap, err)
		}
	} else {
		uv1, _ = gltf.PrimitiveLightmapUVs(prim)
	}
	mesh := LightmapMeshFromAttributes(prim.Positions, prim.Normals, prim.TexCoords0, uv1, prim.Indices)
	if len(prim.Colors0) > 0 {
		mesh.Colors = prim.Colors0
	}
	if err := mesh.Validate(); err != nil {
		return LightmapMesh{}, err
	}
	return mesh, nil
}

// GLTFPBRLightmapUpload configures [UploadGLTFPBRLightmaps].
type GLTFPBRLightmapUpload struct {
	// Label prefixes debug labels on uploaded lightmap textures, samplers, buffers, and bind groups.
	Label string
	// SharedLayout reuses an existing [PBRLightmapGroup] bind group layout instead of creating one.
	SharedLayout *gpu.BindGroupLayout
	// DefaultEncoding selects the [LightmapEncoding] used when a glTF material's lightmap metadata omits an explicit encoding string (defaults to [LightmapLinear]).
	DefaultEncoding LightmapEncoding
	// DisableMipmaps disables mipmap generation on linear and sRGB lightmaps even when glTF samplers request mipmaps. Packed HDR formats ([LightmapRGBM], [LightmapRGBD]) never generate CPU box mipmaps because linear averaging corrupts shared-exponent channels.
	DisableMipmaps bool
	// MaxMipLevels caps generated mipmap chains when mipmaps are enabled; 0 builds the full chain.
	MaxMipLevels uint32
	// Retained keeps CPU shadow copies of every uploaded lightmap texture, sampler, and uniform buffer so the returned [GLTFPBRLightmapSet] recovers automatically after a GPU device loss.
	Retained bool
}

// GLTFPBRLightmapInfo holds the extracted glTF [gltf.LightmapRef], decoded [LightmapEncoding], uploaded GPU texture/sampler, and bound [GPUPBRLightmap] for one material entry in [GLTFPBRLightmapSet].
type GLTFPBRLightmapInfo struct {
	HasLightmap  bool
	Ref          *gltf.LightmapRef
	Encoding     LightmapEncoding
	TextureIndex int
	ImageIndex   int
	SamplerIndex int
	Texture      *GPUTexture
	Sampler      *GPUSampler
	Config       PBRLightmap
	GPU          *GPUPBRLightmap
}

// GLTFPBRLightmapSet owns every lightmap [GPUTexture], [GPUSampler], and [GPUPBRLightmap] uploaded from a [*gltf.Document] by [UploadGLTFPBRLightmaps]. Pair it with [GLTFMaterialSet] from [UploadGLTFMaterials] to draw glTF assets with both their metallic-roughness maps and their baked lightmaps in one [NewPBRLightmapPipeline].
type GLTFPBRLightmapSet struct {
	doc                   *gltf.Document
	layout                *gpu.BindGroupLayout
	ownedLayout           bool
	fallbackTex           *GPUTexture
	fallbackDirTex        *GPUTexture
	fallbackShadowmaskTex *GPUTexture
	defaultSampler        *GPUSampler
	defaultLightmap       *GPUPBRLightmap
	lightmaps             []GLTFPBRLightmapInfo
	textures              []*GPUTexture
	textureByKey          map[gltfTextureKey]*GPUTexture
	samplers              []*GPUSampler
	samplerByIndex        map[int]*GPUSampler
}

// UploadGLTFPBRLightmaps inspects every material in doc via [gltf.Document.MaterialLightmap] (MOZ_lightmap, EXT_lightmap, extras.lightmap), deduplicates and uploads referenced lightmap images and samplers onto dev, and builds one [GPUPBRLightmap] per material (plus a default unlightmapped binding for primitives with Material == -1) sharing a single [PBRLightmapGroup] layout.
//
// If any material, lightmap extension, sampler, or image fails validation, decoding, or GPU upload, every GPU resource allocated during the call is closed before returning the error.
func UploadGLTFPBRLightmaps(cx *core.Scope, dev *gpu.Device, doc *gltf.Document, opts GLTFPBRLightmapUpload) (*GLTFPBRLightmapSet, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidLightmap)
	}
	if doc == nil {
		return nil, fmt.Errorf("%w: nil glTF document", ErrInvalidLightmap)
	}
	if !opts.DefaultEncoding.Valid() {
		return nil, fmt.Errorf("%w: invalid DefaultEncoding %d", ErrInvalidLightmap, opts.DefaultEncoding)
	}
	if opts.SharedLayout != nil && !opts.SharedLayout.Valid() {
		return nil, fmt.Errorf("%w: shared lightmap bind group layout is not valid", ErrInvalidLightmap)
	}

	prefix := opts.Label
	if prefix == "" {
		prefix = "render3d.gltf.lightmap"
	}

	type parsedMatLM struct {
		ref      *gltf.LightmapRef
		encoding LightmapEncoding
		texIdx   int
		imgIdx   int
		sampIdx  int
		srgb     bool
		present  bool
	}
	type plannedSampler struct {
		index       int
		opts        SamplerOptions
		wantMipmaps bool
	}
	type plannedTexture struct {
		key     gltfTextureKey
		mipmaps bool
	}

	parsed := make([]parsedMatLM, len(doc.Materials))
	samplerOrder := make([]int, 0, len(doc.Samplers))
	samplerPlans := make(map[int]plannedSampler, len(doc.Samplers))
	texOrder := make([]gltfTextureKey, 0, len(doc.Images))
	texPlans := make(map[gltfTextureKey]*plannedTexture, len(doc.Images))

	// Pass 1: validate every material's lightmap extension, encoding, sampler, and image index before allocating any GPU resources.
	for i := range doc.Materials {
		ref, err := doc.MaterialLightmap(i)
		if err != nil {
			return nil, fmt.Errorf("%w: glTF material %d: %w", ErrInvalidLightmap, i, err)
		}
		if ref == nil {
			parsed[i] = parsedMatLM{texIdx: -1, imgIdx: -1, sampIdx: -1}
			continue
		}
		enc := opts.DefaultEncoding
		if ref.Encoding != "" {
			enc, err = ParseLightmapEncoding(ref.Encoding)
			if err != nil {
				return nil, fmt.Errorf("gltf material %d: %w", i, err)
			}
		}
		texIdx := ref.Texture.TextureIndex
		if texIdx < 0 || texIdx >= len(doc.Textures) {
			return nil, fmt.Errorf("%w: glTF material %d lightmap texture index %d out of range [0, %d)",
				ErrInvalidLightmap, i, texIdx, len(doc.Textures))
		}
		tex := doc.Textures[texIdx]
		if tex.Source == -1 {
			parsed[i] = parsedMatLM{ref: ref, encoding: enc, texIdx: texIdx, imgIdx: -1, sampIdx: tex.Sampler}
			continue
		}
		if tex.Source < -1 || tex.Source >= len(doc.Images) {
			return nil, fmt.Errorf("%w: glTF material %d lightmap texture %d image index %d out of range [0, %d)",
				ErrInvalidLightmap, i, texIdx, tex.Source, len(doc.Images))
		}
		if tex.Sampler < -1 || tex.Sampler >= len(doc.Samplers) {
			return nil, fmt.Errorf("%w: glTF material %d lightmap texture %d sampler index %d out of range [-1, %d)",
				ErrInvalidLightmap, i, texIdx, tex.Sampler, len(doc.Samplers))
		}

		wantMipmaps := false
		if tex.Sampler >= 0 {
			ps, ok := samplerPlans[tex.Sampler]
			if !ok {
				gs := doc.Samplers[tex.Sampler]
				so, wm, err := SamplerOptionsFromGLTF(gs)
				if err != nil {
					return nil, fmt.Errorf("gltf lightmap sampler %d: %w", tex.Sampler, err)
				}
				so.Retained = opts.Retained
				label := fmt.Sprintf("%s.sampler.%d", prefix, tex.Sampler)
				if so.Label != "" {
					label = fmt.Sprintf("%s.%s", label, so.Label)
				}
				so.Label = label
				ps = plannedSampler{index: tex.Sampler, opts: so, wantMipmaps: wm}
				samplerPlans[tex.Sampler] = ps
				samplerOrder = append(samplerOrder, tex.Sampler)
			}
			wantMipmaps = ps.wantMipmaps
		}

		srgb := enc == LightmapSRGB
		canMip := enc == LightmapLinear || enc == LightmapSRGB
		useMips := canMip && !opts.DisableMipmaps && wantMipmaps
		key := gltfTextureKey{imageIndex: tex.Source, srgb: srgb}
		if tp, ok := texPlans[key]; ok {
			if useMips {
				tp.mipmaps = true
			}
		} else {
			texPlans[key] = &plannedTexture{key: key, mipmaps: useMips}
			texOrder = append(texOrder, key)
		}

		parsed[i] = parsedMatLM{
			ref:      ref,
			encoding: enc,
			texIdx:   texIdx,
			imgIdx:   tex.Source,
			sampIdx:  tex.Sampler,
			srgb:     srgb,
			present:  true,
		}
	}

	set := &GLTFPBRLightmapSet{
		doc:            doc,
		lightmaps:      make([]GLTFPBRLightmapInfo, len(doc.Materials)),
		textureByKey:   make(map[gltfTextureKey]*GPUTexture, len(texOrder)),
		samplerByIndex: make(map[int]*GPUSampler, len(samplerOrder)),
	}
	cleanup := func(err error) (*GLTFPBRLightmapSet, error) {
		_ = set.Close()
		return nil, err
	}

	var err error
	if opts.SharedLayout != nil {
		set.layout = opts.SharedLayout
	} else {
		set.layout, err = pbrLightmapBindGroupLayout(cx, dev, opts.Retained)
		if err != nil {
			return cleanup(err)
		}
		set.ownedLayout = true
	}

	runInScope(cx, func() {
		set.fallbackTex, err = UploadTexturePixels(cx, dev, PixelBuffer{
			Width:  1,
			Height: 1,
			Format: gpu.FormatRGBA8Unorm,
			Pixels: []byte{255, 255, 255, 255},
		}, TextureUpload{
			Label:    prefix + ".fallback_white",
			Retained: opts.Retained,
		})
		if err != nil {
			return
		}
		set.fallbackDirTex, err = UploadTexturePixels(cx, dev, PixelBuffer{
			Width:  1,
			Height: 1,
			Format: gpu.FormatRGBA8Unorm,
			Pixels: []byte{128, 255, 128, 0},
		}, TextureUpload{
			Label:    prefix + ".fallback_directional",
			Retained: opts.Retained,
		})
		if err != nil {
			return
		}
		set.fallbackShadowmaskTex, err = UploadTexturePixels(cx, dev, PixelBuffer{
			Width:  1,
			Height: 1,
			Format: gpu.FormatRGBA8Unorm,
			Pixels: []byte{255, 255, 255, 255},
		}, TextureUpload{
			Label:    prefix + ".fallback_shadowmask",
			Retained: opts.Retained,
		})
	})
	if err != nil {
		return cleanup(err)
	}

	defSampOpts := SamplerLinearClamp()
	defSampOpts.Label = prefix + ".sampler.default_clamp"
	defSampOpts.Retained = opts.Retained
	set.defaultSampler, err = NewGPUSampler(cx, dev, defSampOpts)
	if err != nil {
		return cleanup(err)
	}

	// Pass 2: create deduplicated glTF samplers.
	for _, sampIdx := range samplerOrder {
		ps := samplerPlans[sampIdx]
		gs, err := NewGPUSampler(cx, dev, ps.opts)
		if err != nil {
			return cleanup(fmt.Errorf("gltf lightmap sampler %d: %w", sampIdx, err))
		}
		set.samplers = append(set.samplers, gs)
		set.samplerByIndex[sampIdx] = gs
	}

	// Pass 3: decode each referenced image once and upload unique (imageIndex, sRGB) textures.
	decoded := make(map[int]image.Image, len(texOrder))
	for _, key := range texOrder {
		tp := texPlans[key]
		img, ok := decoded[key.imageIndex]
		if !ok {
			img, err = doc.DecodeImage(key.imageIndex)
			if err != nil {
				return cleanup(fmt.Errorf("%w: glTF lightmap image %d: %w", ErrInvalidTexture, key.imageIndex, err))
			}
			decoded[key.imageIndex] = img
		}
		space := "linear"
		if key.srgb {
			space = "srgb"
		}
		texLabel := fmt.Sprintf("%s.image.%d.%s", prefix, key.imageIndex, space)
		if name := doc.Images[key.imageIndex].Name; name != "" {
			texLabel = fmt.Sprintf("%s.%s", texLabel, name)
		}
		gt, err := UploadTexture(cx, dev, img, TextureUpload{
			Label:        texLabel,
			SRGB:         key.srgb,
			Mipmaps:      tp.mipmaps,
			MaxMipLevels: opts.MaxMipLevels,
			Retained:     opts.Retained,
		})
		if err != nil {
			return cleanup(fmt.Errorf("gltf lightmap image %d (%s): %w", key.imageIndex, space, err))
		}
		set.textures = append(set.textures, gt)
		set.textureByKey[key] = gt
	}

	// Pass 4: create default unlightmapped binding and one GPUPBRLightmap per material.
	set.defaultLightmap, err = NewGPUPBRLightmap(cx, dev, DefaultPBRLightmap(), PBRLightmapOptions{
		Label:                      prefix + ".default",
		SharedLayout:               set.layout,
		FallbackTexture:            set.fallbackTex,
		FallbackDirectionalTexture: set.fallbackDirTex,
		FallbackShadowmaskTexture:  set.fallbackShadowmaskTex,
		FallbackSampler:            set.defaultSampler,
		Retained:                   opts.Retained,
	})
	if err != nil {
		return cleanup(err)
	}

	for i, pm := range parsed {
		cfg := DefaultPBRLightmap()
		var gt *GPUTexture
		var gs *GPUSampler
		if pm.present {
			gt = set.textureByKey[gltfTextureKey{imageIndex: pm.imgIdx, srgb: pm.srgb}]
			gs = set.defaultSampler
			if pm.sampIdx >= 0 {
				gs = set.samplerByIndex[pm.sampIdx]
			}
			cfg.Lightmap = gt
			cfg.LightmapSampler = gs
			cfg.Encoding = pm.encoding
			cfg.Intensity = pm.ref.Intensity
			cfg.RGBMMaxRange = pm.ref.RGBMMaxRange
			cfg.UVTransform = UVTransform{Scale: pm.ref.UVScale, Offset: pm.ref.UVOffset}.Normalized()
		}
		lmLabel := fmt.Sprintf("%s.material.%d", prefix, i)
		if name := doc.Materials[i].Name; name != "" {
			lmLabel = fmt.Sprintf("%s.%s", lmLabel, name)
		}
		gpuLM, err := NewGPUPBRLightmap(cx, dev, cfg, PBRLightmapOptions{
			Label:                      lmLabel,
			SharedLayout:               set.layout,
			FallbackTexture:            set.fallbackTex,
			FallbackDirectionalTexture: set.fallbackDirTex,
			FallbackShadowmaskTexture:  set.fallbackShadowmaskTex,
			FallbackSampler:            set.defaultSampler,
			Retained:                   opts.Retained,
		})
		if err != nil {
			return cleanup(fmt.Errorf("gltf material %d lightmap: %w", i, err))
		}
		var refCopy *gltf.LightmapRef
		if pm.ref != nil {
			cp := *pm.ref
			if cp.Texture.Transform != nil {
				tr := *cp.Texture.Transform
				if tr.TexCoord != nil {
					tc := *tr.TexCoord
					tr.TexCoord = &tc
				}
				cp.Texture.Transform = &tr
			}
			refCopy = &cp
		}
		set.lightmaps[i] = GLTFPBRLightmapInfo{
			HasLightmap:  pm.present,
			Ref:          refCopy,
			Encoding:     pm.encoding,
			TextureIndex: pm.texIdx,
			ImageIndex:   pm.imgIdx,
			SamplerIndex: pm.sampIdx,
			Texture:      gt,
			Sampler:      gs,
			Config:       cfg,
			GPU:          gpuLM,
		}
	}

	return set, nil
}

// Layout returns the shared [PBRLightmapGroup] bind group layout to pass to [NewPBRLightmapPipeline].
func (s *GLTFPBRLightmapSet) Layout() *gpu.BindGroupLayout {
	if s == nil {
		return nil
	}
	return s.layout
}

// Len returns the number of document materials tracked by s (excluding [GLTFPBRLightmapSet.DefaultLightmap]).
func (s *GLTFPBRLightmapSet) Len() int {
	if s == nil {
		return 0
	}
	return len(s.lightmaps)
}

// DefaultLightmap returns the fallback unlightmapped [*GPUPBRLightmap] used for primitives with Material == -1.
func (s *GLTFPBRLightmapSet) DefaultLightmap() *GPUPBRLightmap {
	if s == nil {
		return nil
	}
	return s.defaultLightmap
}

// Lightmap returns the [*GPUPBRLightmap] for glTF material index, or [GLTFPBRLightmapSet.DefaultLightmap] when index == -1. Out-of-range indices and nil receivers return nil.
func (s *GLTFPBRLightmapSet) Lightmap(index int) *GPUPBRLightmap {
	if s == nil {
		return nil
	}
	if index == -1 {
		return s.defaultLightmap
	}
	if index < 0 || index >= len(s.lightmaps) {
		return nil
	}
	return s.lightmaps[index].GPU
}

// Info returns the full [GLTFPBRLightmapInfo] for glTF material index.
func (s *GLTFPBRLightmapSet) Info(index int) (GLTFPBRLightmapInfo, bool) {
	if s == nil || index < 0 || index >= len(s.lightmaps) {
		return GLTFPBRLightmapInfo{}, false
	}
	return s.lightmaps[index], true
}

// LightmapForPrimitive resolves the active [*GPUPBRLightmap] for prim under the KHR_materials_variants variantIndex.
func (s *GLTFPBRLightmapSet) LightmapForPrimitive(prim gltf.Primitive, variantIndex int) *GPUPBRLightmap {
	if s == nil || s.doc == nil {
		return nil
	}
	return s.Lightmap(s.doc.MaterialForPrimitive(prim, variantIndex))
}

// LightmapForVariant resolves the active [*GPUPBRLightmap] for prim under the named KHR_materials_variants variant.
func (s *GLTFPBRLightmapSet) LightmapForVariant(prim gltf.Primitive, variantName string) *GPUPBRLightmap {
	if s == nil || s.doc == nil {
		return nil
	}
	return s.Lightmap(s.doc.MaterialForVariant(prim, variantName))
}

// NewInstance creates an independent [*GPUPBRLightmap] for materialIndex with its own Model matrix while reusing s's shared bind group layout, lightmap texture, and sampler. Useful when multiple scene nodes share one glTF material at different world transforms.
func (s *GLTFPBRLightmapSet) NewInstance(cx *core.Scope, dev *gpu.Device, materialIndex int, model math3d.Mat4, opts PBRLightmapOptions) (*GPUPBRLightmap, error) {
	if !s.Valid() {
		return nil, fmt.Errorf("%w: glTF lightmap set is not valid", ErrInvalidLightmap)
	}
	cfg := DefaultPBRLightmap()
	if materialIndex != -1 {
		info, ok := s.Info(materialIndex)
		if !ok {
			return nil, fmt.Errorf("%w: glTF material index %d out of range [-1, %d)", ErrInvalidLightmap, materialIndex, len(s.lightmaps))
		}
		cfg = info.Config
	}
	cfg.Model = model
	if opts.SharedLayout == nil {
		opts.SharedLayout = s.layout
	}
	if opts.FallbackTexture == nil {
		opts.FallbackTexture = s.fallbackTex
	}
	if opts.FallbackDirectionalTexture == nil {
		opts.FallbackDirectionalTexture = s.fallbackDirTex
	}
	if opts.FallbackShadowmaskTexture == nil {
		opts.FallbackShadowmaskTexture = s.fallbackShadowmaskTex
	}
	if opts.FallbackSampler == nil {
		opts.FallbackSampler = s.defaultSampler
	}
	return NewGPUPBRLightmap(cx, dev, cfg, opts)
}

// TextureCount returns the number of unique baked lightmap textures uploaded from the document (excluding the internal 1x1 fallback).
func (s *GLTFPBRLightmapSet) TextureCount() int {
	if s == nil {
		return 0
	}
	return len(s.textures)
}

// SamplerCount returns the number of deduplicated glTF lightmap samplers uploaded from the document (excluding the internal clamp default sampler).
func (s *GLTFPBRLightmapSet) SamplerCount() int {
	if s == nil {
		return 0
	}
	return len(s.samplers)
}

// ByteSize returns the total GPU memory held by all uploaded lightmap textures, fallback texture, and uniform buffers in s.
func (s *GLTFPBRLightmapSet) ByteSize() uint64 {
	if s == nil {
		return 0
	}
	var total uint64
	if s.fallbackTex != nil {
		total += s.fallbackTex.ByteSize()
	}
	if s.fallbackDirTex != nil {
		total += s.fallbackDirTex.ByteSize()
	}
	if s.fallbackShadowmaskTex != nil {
		total += s.fallbackShadowmaskTex.ByteSize()
	}
	if s.defaultLightmap != nil {
		total += s.defaultLightmap.ByteSize()
	}
	for i := range s.lightmaps {
		total += s.lightmaps[i].GPU.ByteSize()
	}
	for _, t := range s.textures {
		total += t.ByteSize()
	}
	return total
}

// Valid reports whether every layout, texture, sampler, and lightmap binding owned by s is open on a live device.
func (s *GLTFPBRLightmapSet) Valid() bool {
	if s == nil || s.layout == nil || !s.layout.Valid() || !s.fallbackTex.Valid() || !s.fallbackDirTex.Valid() || !s.fallbackShadowmaskTex.Valid() || !s.defaultSampler.Valid() || !s.defaultLightmap.Valid() {
		return false
	}
	for i := range s.lightmaps {
		if !s.lightmaps[i].GPU.Valid() {
			return false
		}
	}
	for _, t := range s.textures {
		if !t.Valid() {
			return false
		}
	}
	for _, samp := range s.samplers {
		if !samp.Valid() {
			return false
		}
	}
	return true
}

// Close releases every GPU resource owned by s immediately instead of waiting for scope disposal. Safe to call on nil or more than once.
func (s *GLTFPBRLightmapSet) Close() error {
	if s == nil {
		return nil
	}
	var err error
	for i := range s.lightmaps {
		if s.lightmaps[i].GPU != nil {
			err = errors.Join(err, s.lightmaps[i].GPU.Close())
		}
	}
	if s.defaultLightmap != nil {
		err = errors.Join(err, s.defaultLightmap.Close())
	}
	for _, samp := range s.samplers {
		if samp != nil {
			err = errors.Join(err, samp.Close())
		}
	}
	if s.defaultSampler != nil {
		err = errors.Join(err, s.defaultSampler.Close())
	}
	for _, t := range s.textures {
		if t != nil {
			err = errors.Join(err, t.Close())
		}
	}
	if s.fallbackShadowmaskTex != nil {
		err = errors.Join(err, s.fallbackShadowmaskTex.Close())
	}
	if s.fallbackDirTex != nil {
		err = errors.Join(err, s.fallbackDirTex.Close())
	}
	if s.fallbackTex != nil {
		err = errors.Join(err, s.fallbackTex.Close())
	}
	if s.ownedLayout && s.layout != nil {
		err = errors.Join(err, s.layout.Close())
	}
	return err
}
