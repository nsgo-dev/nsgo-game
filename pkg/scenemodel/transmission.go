package scenemodel

import (
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"math"
	"slices"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const sceneTransDrawUniformSize = render3d.PBRDrawUniformSize + 32

const transSnapshotCopyWGSL = `
@group(0) @binding(0) var snap_src_tex: texture_2d<f32>;
@group(0) @binding(1) var snap_src_samp: sampler;

struct CopyVertexOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_copy(@builtin(vertex_index) vid: u32) -> CopyVertexOut {
	var out: CopyVertexOut;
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

@fragment
fn fs_copy(in: CopyVertexOut) -> @location(0) vec4<f32> {
	return textureSampleLevel(snap_src_tex, snap_src_samp, in.uv, 0.0);
}
`

// drawUniformSize returns the size of a part's draw uniform buffer: the transmissive layout for a part registered as transmissive, render3d's PBR draw uniform otherwise.
func drawUniformSize(trans bool) uint64 {
	if trans {
		return sceneTransDrawUniformSize
	}
	return render3d.PBRDrawUniformSize
}

// encodeTransDrawUniform encodes u into dst as encodeDrawUniform does, followed by trans_params (transmission, effective IOR, volume thickness factor, inverse Beer-Lambert attenuation distance) and volume_attenuation (linear RGB attenuation color, dispersion).
func encodeTransDrawUniform(dst []byte, u *render3d.PBRDrawUniform, m *Material) []byte {
	dst = dst[:sceneTransDrawUniformSize]
	encodeDrawUniform(u, m, dst[:render3d.PBRDrawUniformSize])
	tr := min(max(m.Transmission, 0), 1)
	if math.IsNaN(float64(tr)) || math.IsInf(float64(tr), 0) {
		tr = 0
	}
	ior := m.EffectiveIOR()
	if math.IsNaN(float64(ior)) || math.IsInf(float64(ior), 0) || ior < 1 {
		ior = render3d.DefaultMaterialIOR
	}
	thickness, invAttenDist, attenColor := EncodeVolumeTransmissionParams(m)
	binary.LittleEndian.PutUint32(dst[render3d.PBRDrawUniformSize+0:], math.Float32bits(tr))
	binary.LittleEndian.PutUint32(dst[render3d.PBRDrawUniformSize+4:], math.Float32bits(ior))
	binary.LittleEndian.PutUint32(dst[render3d.PBRDrawUniformSize+8:], math.Float32bits(thickness))
	binary.LittleEndian.PutUint32(dst[render3d.PBRDrawUniformSize+12:], math.Float32bits(invAttenDist))
	binary.LittleEndian.PutUint32(dst[render3d.PBRDrawUniformSize+16:], math.Float32bits(attenColor[0]))
	binary.LittleEndian.PutUint32(dst[render3d.PBRDrawUniformSize+20:], math.Float32bits(attenColor[1]))
	binary.LittleEndian.PutUint32(dst[render3d.PBRDrawUniformSize+24:], math.Float32bits(attenColor[2]))
	binary.LittleEndian.PutUint32(dst[render3d.PBRDrawUniformSize+28:], 0)
	return dst
}

const transmissiveHelpersWGSL = `
fn sm_pow5(x: f32) -> f32 {
	let c = clamp(x, 0.0, 1.0);
	let c2 = c * c;
	return c2 * c2 * c;
}

fn sm_dielectric_f0(ior: f32) -> f32 {
	if (ior <= 0.0) {
		return 0.04;
	}
	let r = (ior - 1.0) / (ior + 1.0);
	return r * r;
}

fn sm_beer_lambert(atten_color: vec3<f32>, inv_atten_dist: f32, thickness: f32) -> vec3<f32> {
	let exponent = thickness * inv_atten_dist;
	if (!(exponent > 0.0)) {
		return vec3<f32>(1.0, 1.0, 1.0);
	}
	let c = clamp(atten_color, vec3<f32>(1e-5, 1e-5, 1e-5), vec3<f32>(1.0, 1.0, 1.0));
	return pow(c, vec3<f32>(exponent, exponent, exponent));
}

fn sm_refract(incident: vec3<f32>, n: vec3<f32>, eta: f32) -> vec3<f32> {
	let ndoti = dot(n, incident);
	let k = 1.0 - eta * eta * (1.0 - ndoti * ndoti);
	if (k < 0.0) {
		return incident;
	}
	return incident * eta - n * (eta * ndoti + sqrt(max(k, 0.0)));
}

fn sm_refraction_uv_offset(world_pos: vec3<f32>, n: vec3<f32>, v: vec3<f32>, ior: f32, thickness: f32) -> vec2<f32> {
	if (!(thickness > 0.0) || !(ior > 1.0)) {
		return vec2<f32>(0.0, 0.0);
	}
	let refr = sm_refract(-v, n, 1.0 / ior);
	let exit_pos = world_pos + refr * thickness;
	let entry_clip = camera.view_proj * vec4<f32>(world_pos, 1.0);
	let exit_clip = camera.view_proj * vec4<f32>(exit_pos, 1.0);
	if (entry_clip.w <= 1e-4 || exit_clip.w <= 1e-4) {
		return vec2<f32>(0.0, 0.0);
	}
	let entry_ndc = entry_clip.xy / entry_clip.w;
	let exit_ndc = exit_clip.xy / exit_clip.w;
	return vec2<f32>((exit_ndc.x - entry_ndc.x) * 0.5, -(exit_ndc.y - entry_ndc.y) * 0.5);
}

fn sm_pbr_brdf_trans(
	n: vec3<f32>,
	v: vec3<f32>,
	l: vec3<f32>,
	base_color: vec3<f32>,
	metallic: f32,
	roughness: f32,
	f0_dielectric: f32,
	transmission: f32,
) -> vec3<f32> {
	let ndotl = dot(n, l);
	let ndotv_raw = dot(n, v);
	if (ndotl <= 0.0 || ndotv_raw <= 0.0) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let ndotv = max(ndotv_raw, 1e-4);
	let m = clamp(metallic, 0.0, 1.0);
	let r = clamp(roughness, 0.045, 1.0);
	let tr = clamp(transmission, 0.0, 1.0);
	let a = r * r;
	let a2 = a * a;
	let pi = 3.14159265;
	let f0 = mix(vec3<f32>(f0_dielectric, f0_dielectric, f0_dielectric), base_color, m);
	let h_raw = v + l;
	let h_len2 = dot(h_raw, h_raw);
	if (h_len2 <= 1e-8) {
		return (vec3<f32>(1.0, 1.0, 1.0) - f0) * ((1.0 - m) * (1.0 - tr) / pi) * base_color;
	}
	let h = h_raw / sqrt(h_len2);
	let ndoth = max(dot(n, h), 0.0);
	let vdoth = max(dot(v, h), 0.0);

	let denom = ndoth * ndoth * (a2 - 1.0) + 1.0;
	let d = a2 / max(pi * denom * denom, 1e-7);

	let gv = ndotl * sqrt(ndotv * ndotv * (1.0 - a2) + a2);
	let gl = ndotv * sqrt(ndotl * ndotl * (1.0 - a2) + a2);
	let vis = 0.5 / max(gv + gl, 1e-6);

	let f = f0 + (vec3<f32>(1.0, 1.0, 1.0) - f0) * sm_pow5(1.0 - vdoth);
	let spec = d * vis * f;
	let diff = (vec3<f32>(1.0, 1.0, 1.0) - f) * ((1.0 - m) * (1.0 - tr) / pi) * base_color;
	return diff + spec;
}

fn sm_cluster_light_radiance_trans(
	light: ClusterLightGPU,
	world_pos: vec3<f32>,
	n: vec3<f32>,
	v: vec3<f32>,
	base_color: vec3<f32>,
	metallic: f32,
	roughness: f32,
	f0_dielectric: f32,
	transmission: f32,
	draw_layer: u32,
	spot_vis: vec4<f32>,
) -> vec3<f32> {
	if (!light_mask_matches(light.mask_pad.x, draw_layer)) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let intensity = light.color_intensity.w;
	if (light.pos_range.w <= 0.0 || intensity <= 0.0) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	// A rectangular area light shades with render3d's area light term; scaling the base color by the share that is not transmitted attenuates its diffuse part the way sm_pbr_brdf_trans does (its specular part keeps the default dielectric F0).
	if (light.dir_kind.w > 1.5) {
		return area_light_radiance(light, world_pos, n, v, base_color * (1.0 - transmission * (1.0 - metallic)), metallic, roughness) * cluster_light_shadow_vis(light, spot_vis);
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
	} else if (atten > 0.0 && light.cookie_uv_rect.z > 0.0) {
		cookie = sample_point_cookie(-l, light.cookie_view_proj[0], light.cookie_uv_rect);
	}
	let ndotl = dot(n, l);
	if (atten <= 0.0 || ndotl <= 0.0) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	return sm_pbr_brdf_trans(n, v, l, base_color, metallic, roughness, f0_dielectric, transmission) * (light.color_intensity.rgb * cookie * (intensity * atten * ndotl * svis));
}

fn sm_shade_pbr_rig_trans(
	world_pos: vec3<f32>,
	normal: vec3<f32>,
	view_dir: vec3<f32>,
	base_color: vec3<f32>,
	metallic: f32,
	roughness: f32,
	f0_dielectric: f32,
	transmission: f32,
	shadow_vis: f32,
	point0_vis: f32,
	spot_vis: vec4<f32>,
	draw_layer: u32,
) -> vec3<f32> {
	let n = normalize(normal);
	let v = normalize(view_dir);
	let tr = clamp(transmission, 0.0, 1.0);
	var lo = lights.ambient.xyz * base_color * (1.0 - tr);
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
		var vis = 1.0;
		if (di == 0u) {
			vis = shadow_vis;
		}
		if (ndotl > 0.0) {
			lo = lo + sm_pbr_brdf_trans(n, v, l, base_color, metallic, roughness, f0_dielectric, tr) * dl.color.xyz * (ndotl * vis);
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
			var pvis = 1.0;
			if (pi_idx == 0u) {
				pvis = point0_vis;
			}
			if (ndotl > 0.0) {
				if (lights.point_cookie_uv[pi_idx].z > 0.0) {
					let cookie = sample_point_cookie(-l, lights.point_cookie_inv_rot[pi_idx], lights.point_cookie_uv[pi_idx]);
					lo = lo + sm_pbr_brdf_trans(n, v, l, base_color, metallic, roughness, f0_dielectric, tr) * (pl.color.xyz * cookie * (atten * ndotl * pvis));
				} else {
					lo = lo + sm_pbr_brdf_trans(n, v, l, base_color, metallic, roughness, f0_dielectric, tr) * (pl.color.xyz * atten * ndotl * pvis);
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
			let svis = spot_vis_for_tile(spot_vis, spot_shadow_tile_for_slot(si));
			if (atten > 0.0 && ndotl > 0.0) {
				let cookie = sample_spot_cookie(world_pos, lights.spot_cookie_vp[si], lights.spot_cookie_uv[si]);
				lo = lo + sm_pbr_brdf_trans(n, v, l, base_color, metallic, roughness, f0_dielectric, tr) * (sl.color_offset.xyz * cookie * (atten * ndotl * svis));
			}
		}
	}
	return lo;
}

fn sm_evaluate_probe_ibl_trans(
	world_pos: vec3<f32>,
	normal: vec3<f32>,
	view_dir: vec3<f32>,
	base_color: vec3<f32>,
	metallic: f32,
	roughness: f32,
	ao: f32,
	f0_dielectric: f32,
	transmission: f32,
) -> vec3<f32> {
	let n = normalize(normal);
	let v = normalize(view_dir);
	let m = clamp(metallic, 0.0, 1.0);
	let rough = clamp(roughness, 0.0, 1.0);
	let tr = clamp(transmission, 0.0, 1.0);
	let n_dot_v = max(dot(n, v), 0.0);
	let f0 = mix(vec3<f32>(f0_dielectric, f0_dielectric, f0_dielectric), base_color, m);
	let f = probe_fresnel_schlick_roughness(n_dot_v, f0, rough);
	let k_d = (vec3<f32>(1.0, 1.0, 1.0) - f) * ((1.0 - m) * (1.0 - tr));
	let irradiance = evaluate_probe_irradiance_sh(n);
	let diffuse = k_d * base_color * (irradiance * 0.31830989);
	let r = reflect(-v, n);
	let prefiltered = sample_probe_specular(world_pos, r, rough);
	let brdf = probe_env_brdf_approx(f0, rough, n_dot_v);
	let specular = prefiltered * brdf;
	return (diffuse + specular) * (ao * probe_ibl.params.x);
}

fn sm_transmission_term(
	n: vec3<f32>,
	v: vec3<f32>,
	base_color: vec3<f32>,
	metallic: f32,
	f0_dielectric: f32,
	transmission: f32,
	bg_linear: vec3<f32>,
) -> vec3<f32> {
	if (transmission <= 0.0) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let ndv = max(dot(n, v), 1e-4);
	let f0 = mix(vec3<f32>(f0_dielectric, f0_dielectric, f0_dielectric), base_color, metallic);
	let f_view = f0 + (vec3<f32>(1.0, 1.0, 1.0) - f0) * sm_pow5(1.0 - ndv);
	return (vec3<f32>(1.0, 1.0, 1.0) - f_view) * ((1.0 - metallic) * transmission) * base_color * bg_linear;
}
`

const transmissiveClusteredShadeWGSL = `
fn sm_shade_pbr_clustered_trans(
	world_pos: vec3<f32>,
	normal: vec3<f32>,
	view_dir: vec3<f32>,
	base_color: vec3<f32>,
	metallic: f32,
	roughness: f32,
	f0_dielectric: f32,
	transmission: f32,
	shadow_vis: f32,
	point0_vis: f32,
	spot_vis: vec4<f32>,
	frag_pos: vec4<f32>,
	draw_layer: u32,
) -> vec3<f32> {
	var lo = sm_shade_pbr_rig_trans(world_pos, normal, view_dir, base_color, metallic, roughness, f0_dielectric, transmission, shadow_vis, point0_vis, spot_vis, draw_layer);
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
		lo = lo + sm_cluster_light_radiance_trans(cluster_lights[light_idx], world_pos, n, v, base_color, metallic, roughness, f0_dielectric, transmission, draw_layer, spot_vis);
	}
	return lo;
}
`

const transmissiveFallbackShadeWGSL = `
fn sm_shade_pbr_clustered_trans(
	world_pos: vec3<f32>,
	normal: vec3<f32>,
	view_dir: vec3<f32>,
	base_color: vec3<f32>,
	metallic: f32,
	roughness: f32,
	f0_dielectric: f32,
	transmission: f32,
	shadow_vis: f32,
	point0_vis: f32,
	spot_vis: vec4<f32>,
	frag_pos: vec4<f32>,
	draw_layer: u32,
) -> vec3<f32> {
	var lo = sm_shade_pbr_rig_trans(world_pos, normal, view_dir, base_color, metallic, roughness, f0_dielectric, transmission, shadow_vis, point0_vis, spot_vis, draw_layer);
	let n = normalize(normal);
	let v = normalize(view_dir);
	let count = min(fallback_lights.info.x, 16u);
	for (var i: u32 = 0u; i < count; i = i + 1u) {
		lo = lo + sm_cluster_light_radiance_trans(fallback_lights.local[i], world_pos, n, v, base_color, metallic, roughness, f0_dielectric, transmission, draw_layer, spot_vis);
	}
	return lo;
}
`

func buildTransmissiveShaderPreludeWGSL(fallback bool) string {
	probeIBLWGSL := rebindProbeIBLDrawGroup(render3d.ProbeIBLWGSLForGroup(render3d.PBRDrawGroup))
	dirShadowWGSL := sceneDirShadowWGSL()
	spotShadowWGSL := rebindGroup1(render3d.SpotShadowAtlasWGSLForGroup(render3d.LightGroup), 8, 9, 10)
	pointShadowWGSL := rebindGroup1(render3d.PointShadowWGSLForGroup(render3d.LightGroup), 11, 12, 13)
	localLightsWGSL := render3d.ClusteredLocalBindingsWGSL(render3d.LightGroup, sceneClusterBaseBinding)
	clusteredTransShade := transmissiveClusteredShadeWGSL
	if fallback {
		localLightsWGSL = render3d.ClusteredFallbackLocalBindingsWGSL(render3d.LightGroup, sceneClusterBaseBinding)
		clusteredTransShade = transmissiveFallbackShadeWGSL
	}

	return stripWGSLFunctions(render3d.CameraWGSL+
		render3d.LightWGSL+"\n"+
		localLightsWGSL+"\n"+
		render3d.FogWGSL+"\n"+
		render3d.FogCameraWGSL+"\n"+
		sceneEnvDeclWGSL+"\n"+
		probeIBLWGSL+"\n"+
		dirShadowWGSL+"\n"+
		spotShadowWGSL+"\n"+
		pointShadowWGSL+"\n"+
		render3d.TransmissionBackgroundWGSL+"\n"+
		sceneTonemapWGSL+"\n"+
		transmissiveHelpersWGSL+"\n"+
		clusteredTransShade+`
struct TransPBRDrawUniform {
	model: mat4x4<f32>,
	normal_matrix: mat4x4<f32>,
	base_color: vec4<f32>,
	pbr_params: vec4<f32>,
	emissive: vec4<f32>,
	visibility: vec4<u32>,
	uv_transform: vec4<f32>,
	ext_params: vec4<f32>,
	trans_params: vec4<f32>,
	volume_attenuation: vec4<f32>,
}

@group(2) @binding(0) var<uniform> pbr_draw: TransPBRDrawUniform;
@group(2) @binding(6) var base_tex: texture_2d<f32>;
@group(2) @binding(7) var base_samp: sampler;
@group(2) @binding(8) var trans_tex: texture_2d<f32>;
@group(2) @binding(9) var trans_samp: sampler;
@group(2) @binding(10) var mr_tex: texture_2d<f32>;
@group(2) @binding(11) var mr_samp: sampler;
@group(2) @binding(12) var occlusion_tex: texture_2d<f32>;
@group(2) @binding(13) var occlusion_samp: sampler;
@group(2) @binding(14) var emissive_tex: texture_2d<f32>;
@group(2) @binding(15) var emissive_samp: sampler;
@group(2) @binding(16) var thickness_tex: texture_2d<f32>;
@group(2) @binding(17) var thickness_samp: sampler;

struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world_pos: vec3<f32>,
	@location(1) world_normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) local_pos: vec3<f32>,
	@location(4) local_normal: vec3<f32>,
}

`+uvTransformWGSL+`
@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	let world = pbr_draw.model * vec4<f32>(in.pos, 1.0);
	out.clip = camera.view_proj * world;
	out.world_pos = world.xyz;
	out.world_normal = (pbr_draw.normal_matrix * vec4<f32>(in.normal, 0.0)).xyz;
	out.uv = sm_transform_uv(in.uv, pbr_draw.uv_transform, pbr_draw.emissive.w);
	out.local_pos = in.pos;
	out.local_normal = in.normal;
	return out;
}
`+triplanarWeightsWGSL+baseColorSampleWGSL+pbrMapsSampleWGSL+`
fn sample_trans(uv: vec2<f32>, local_pos: vec3<f32>, local_normal: vec3<f32>) -> vec4<f32> {
	if ((pbr_draw.visibility.y & 131072u) != 0u) {
		let s = triplanar_sample(local_pos, local_normal);
		return textureSample(trans_tex, trans_samp, s.uv_x) * s.tw.x + textureSample(trans_tex, trans_samp, s.uv_y) * s.tw.y + textureSample(trans_tex, trans_samp, s.uv_z) * s.tw.z;
	}
	return textureSample(trans_tex, trans_samp, uv);
}

fn sample_thickness(uv: vec2<f32>, local_pos: vec3<f32>, local_normal: vec3<f32>) -> vec4<f32> {
	if ((pbr_draw.visibility.y & 131072u) != 0u) {
		let s = triplanar_sample(local_pos, local_normal);
		return textureSample(thickness_tex, thickness_samp, s.uv_x) * s.tw.x + textureSample(thickness_tex, thickness_samp, s.uv_y) * s.tw.y + textureSample(thickness_tex, thickness_samp, s.uv_z) * s.tw.z;
	}
	return textureSample(thickness_tex, thickness_samp, uv);
}
`, transmissiveUnusedWGSLFunctions...)
}

// transmissiveUnusedWGSLFunctions are the clearcoat helpers render3d's light, clustered and probe WGSL declare; the transmissive shader does not shade the coat, and dropping them keeps its source under the shader compiler's 64 KiB limit. This works around https://github.com/nsgo-dev/nsgo/issues/3308 and can be removed once NSGo lifts that limit.
var transmissiveUnusedWGSLFunctions = []string{
	"pbr_brdf_clearcoat",
	"shade_pbr_clearcoat_layered_spots",
	"shade_pbr_clearcoat_layered",
	"cluster_light_radiance_clearcoat_shadowed",
	"cluster_light_radiance_clearcoat",
	"shade_pbr_clustered_clearcoat_layered_spots",
	"shade_pbr_clustered_clearcoat_layered",
	"evaluate_probe_ibl_clearcoat",
}

// stripWGSLFunctions removes every top-level declaration of each named function from src, from its "fn name(" line through the closing brace at the start of a line. It panics when a name is not declared, so a renamed render3d helper fails instead of silently keeping its bytes. It exists to work around https://github.com/nsgo-dev/nsgo/issues/3308 (NSGo's 64 KiB WGSL source limit); remove it with its callers once that is fixed.
func stripWGSLFunctions(src string, names ...string) string {
	type byteSpan struct{ lo, hi int }
	spans := make([]byteSpan, 0, len(names))
	for _, name := range names {
		head := "\nfn " + name + "("
		found := false
		searchFrom := 0
		for {
			rel := strings.Index(src[searchFrom:], head)
			if rel < 0 {
				break
			}
			start := searchFrom + rel
			end := strings.Index(src[start+1:], "\n}\n")
			if end < 0 {
				panic("scenemodel: unterminated WGSL function " + name)
			}
			lo := start + 1
			hi := lo + end + len("\n}\n")
			spans = append(spans, byteSpan{lo: lo, hi: hi})
			searchFrom = hi - 1
			found = true
		}
		if !found {
			panic("scenemodel: WGSL function " + name + " is not declared")
		}
	}
	if len(spans) == 0 {
		return src
	}
	slices.SortFunc(spans, func(a, b byteSpan) int {
		return cmp.Compare(a.lo, b.lo)
	})
	removed := 0
	for _, sp := range spans {
		removed += sp.hi - sp.lo
	}
	var b strings.Builder
	b.Grow(len(src) - removed)
	pos := 0
	for _, sp := range spans {
		if sp.lo > pos {
			b.WriteString(src[pos:sp.lo])
		}
		if sp.hi > pos {
			pos = sp.hi
		}
	}
	if pos < len(src) {
		b.WriteString(src[pos:])
	}
	return b.String()
}

// transmissiveFragmentBodyWGSL shades a transmissive part like litFragmentBodyWGSL (the metallic-roughness, occlusion and emissive maps included) plus the background transmitted through it.
const transmissiveFragmentBodyWGSL = `
@fragment
fn fs_main(in: VertexOut, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {
	// Sample in uniform control flow, before any cutout, alpha-hash or dither discard.
	let texel = sample_base_color(in.uv, in.local_pos, in.local_normal);
	let tr_sample = sample_trans(in.uv, in.local_pos, in.local_normal);
	let mr_texel = sample_mr(in.uv, in.local_pos, in.local_normal);
	let occlusion_texel = sample_occlusion(in.uv, in.local_pos, in.local_normal);
	let emissive_texel = sample_emissive(in.uv, in.local_pos, in.local_normal);
	let thick_sample = sample_thickness(in.uv, in.local_pos, in.local_normal);
	let base = pbr_draw.base_color * texel;
	if (pbr_draw.pbr_params.z > 0.0 && base.a < pbr_draw.pbr_params.z) {
		discard;
	}
	if ((pbr_draw.visibility.y & 65536u) != 0u && base.a <= alpha_hash_threshold(in.clip.xy)) {
		discard;
	}
	let vis_dissolve = pbr_draw.visibility.y & 65535u;
	if (vis_dissolve > 0u && visibility_dither_discard(vis_dissolve, pbr_draw.visibility.y, in.clip.xy)) {
		discard;
	}
	var n = normalize(in.world_normal);
	if (pbr_draw.pbr_params.w > 0.5 && !front_facing) {
		n = -n;
	}
	let view_dir = normalize(camera.eye.xyz - in.world_pos * camera.eye.w);
	// glTF: roughness in green, metalness in blue, occlusion in red blended by its strength (visibility.w, as f32 bits), emission multiplied by the emissive texel.
	let metallic = clamp(pbr_draw.pbr_params.x * mr_texel.b, 0.0, 1.0);
	let roughness = clamp(pbr_draw.pbr_params.y * mr_texel.g, 0.045, 1.0);
	let ao = 1.0 + bitcast<f32>(pbr_draw.visibility.w) * (occlusion_texel.r - 1.0);
	let emissive = pbr_draw.emissive.rgb * emissive_texel.rgb;
	let transmission = clamp(pbr_draw.trans_params.x * tr_sample.r, 0.0, 1.0);
	let f0_dielectric = sm_dielectric_f0(pbr_draw.trans_params.y);
	var dir_vis: f32 = 1.0;
	if (scene_env.params.z > 0.5) {
		dir_vis = scene_dir_shadow(in.world_pos, n);
	}
	var pt_vis: f32 = 1.0;
	if (scene_env.params.w > 0.5) {
		pt_vis = sample_point_shadow(in.world_pos, n);
	}
	var spot_vis = vec4<f32>(1.0, 1.0, 1.0, 1.0);
	if (scene_env.extra.x > 0.5) {
		spot_vis = sample_spot_shadow_atlas(in.world_pos, n);
	}
	let ior = max(select(1.5, pbr_draw.trans_params.y, pbr_draw.trans_params.y > 0.0), 1.0);
	let thickness = max(pbr_draw.trans_params.z * thick_sample.g, 0.0);
	let inv_atten_dist = max(pbr_draw.trans_params.w, 0.0);
	let atten_color = pbr_draw.volume_attenuation.xyz;
	let dispersion = max(pbr_draw.volume_attenuation.w, 0.0);
	var bg_linear = vec3<f32>(0.0, 0.0, 0.0);
	if (thickness > 0.0 && ior > 1.0) {
		let bg_dims_u = textureDimensions(transmission_bg_tex);
		let bg_dims = vec2<f32>(max(f32(bg_dims_u.x), 1.0), max(f32(bg_dims_u.y), 1.0));
		let uv_min = transmission_bg.uv_scale_min.zw;
		let uv_max = transmission_bg.uv_max_flags.xy;
		let uv_span = max(uv_max - uv_min, vec2<f32>(0.0, 0.0));
		let base_uv = clamp((in.clip.xy / bg_dims) * transmission_bg.uv_scale_min.xy, uv_min, uv_max);
		if (dispersion > 0.0) {
			let half_spread = (ior - 1.0) * 0.025 * dispersion;
			let off_r = sm_refraction_uv_offset(in.world_pos, n, view_dir, max(ior - half_spread, 1.0), thickness) * uv_span;
			let off_g = sm_refraction_uv_offset(in.world_pos, n, view_dir, ior, thickness) * uv_span;
			let off_b = sm_refraction_uv_offset(in.world_pos, n, view_dir, ior + half_spread, thickness) * uv_span;
			bg_linear = vec3<f32>(
				ext_sample_transmission_bg_uv(base_uv + off_r, roughness).r,
				ext_sample_transmission_bg_uv(base_uv + off_g, roughness).g,
				ext_sample_transmission_bg_uv(base_uv + off_b, roughness).b,
			);
		} else {
			let off = sm_refraction_uv_offset(in.world_pos, n, view_dir, ior, thickness) * uv_span;
			bg_linear = ext_sample_transmission_bg_uv(base_uv + off, roughness);
		}
	} else {
		bg_linear = ext_sample_transmission_bg(in.clip.xy, roughness);
	}
	let vol_atten = sm_beer_lambert(atten_color, inv_atten_dist, thickness);
	// trans_weight is the fraction of the background the surface and volume let through, per channel.
	let trans_weight = sm_transmission_term(n, view_dir, base.rgb, metallic, f0_dielectric, transmission, vec3<f32>(1.0, 1.0, 1.0)) * vol_atten;
	let transmitted = trans_weight * bg_linear;
	// Occlusion darkens the ambient term sm_shade_pbr_clustered_trans adds and the image-based light, never direct light or the transmitted background.
	var lit = sm_shade_pbr_clustered_trans(in.world_pos, n, view_dir, base.rgb, metallic, roughness, f0_dielectric, transmission, dir_vis, pt_vis, spot_vis, in.clip, pbr_draw.visibility.x) + lights.ambient.xyz * base.rgb * ((1.0 - transmission) * (ao - 1.0)) + emissive;
	if (probe_ibl.params.x > 0.0) {
		lit = lit + sm_evaluate_probe_ibl_trans(in.world_pos, n, view_dir, base.rgb, metallic, roughness, ao, f0_dielectric, transmission);
	}
	// The background already carries the fog along its whole view ray (and, for display output, exposure and tone mapping), so the transmissive tails add the transmitted term after them, and the fog in front of the surface covers only the part of it the background does not show through: a clear pane adds no fog of its own.
	let fog_f = fog_factor(fog_camera_pos(in.world_pos), in.world_pos, fog);
	let fogged = lit * (1.0 - fog_f) + fog.color_opacity.xyz * (fog_f * (vec3<f32>(1.0, 1.0, 1.0) - trans_weight));
`

const (
	// transmissiveDisplayTailWGSL ends the transmissive fragment for display output. The background holds display values (fogged, exposed and tone-mapped, then decoded from sRGB to linear), so the transmitted term is added after the surface's own light is tone-mapped and is never exposed, fogged or tone-mapped a second time.
	transmissiveDisplayTailWGSL = `	let display = linear_to_srgb(scene_tonemap_display(fogged, scene_env.params.x, scene_env.params.y) + transmitted);
	var alpha = 1.0;
	if (pbr_draw.emissive.w > 0.5) {
		alpha = base.a;
	}
	return vec4<f32>(display, alpha);
}
`
	// transmissiveLinearTailWGSL ends the transmissive fragment for linear output. The background holds linear scene light that is already fogged, so the transmitted term is added after the surface's own light is fogged.
	transmissiveLinearTailWGSL = `	var alpha = 1.0;
	if (pbr_draw.emissive.w > 0.5) {
		alpha = base.a;
	}
	return vec4<f32>(fogged + transmitted, alpha);
}
`
)

var (
	transmissivePreludeOnce [2]sync.Once
	transmissivePreludeVal  [2]string
)

func transmissiveShaderPreludeWGSL(fallback bool) string {
	idx := 0
	if fallback {
		idx = 1
	}
	transmissivePreludeOnce[idx].Do(func() {
		transmissivePreludeVal[idx] = buildTransmissiveShaderPreludeWGSL(fallback)
	})
	return transmissivePreludeVal[idx]
}

func transmissiveShaderWGSLFor(fallback, linearOutput bool) string {
	tail := transmissiveDisplayTailWGSL
	if linearOutput {
		tail = transmissiveLinearTailWGSL
	}
	return transmissiveShaderPreludeWGSL(fallback) + transmissiveFragmentBodyWGSL + tail
}

func (r *Renderer) effectiveColorFormat() gpu.TextureFormat {
	if r.opts.ColorFormat != gpu.FormatUndefined {
		return r.opts.ColorFormat
	}
	if r.dev != nil {
		return r.dev.SurfaceFormat()
	}
	return gpu.FormatRGBA8Unorm
}

func (r *Renderer) effectiveDepthFormat() gpu.TextureFormat {
	if r.opts.DepthFormat != gpu.FormatUndefined {
		return r.opts.DepthFormat
	}
	return gpu.FormatDepth24Plus
}

func (r *Renderer) transmissionBGNeedsSRGBDecode() bool {
	return !r.opts.LinearOutput && !r.effectiveColorFormat().IsSRGB()
}

// transPipelineID maps a transmissive part's PipelineID to its index in r.transPipes: the transmissive shader does not draw normal maps, toon or lit feature variants, so those bits are dropped.
func transPipelineID(id uint32) uint32 {
	return id &^ (normalMapPipelineBit | toonPipelineBit | featurePipelineBit)
}

// ensureTransmissionResources lazily creates the transmission background, the transmissive draw layout and the transmissive shader module the first time a frame plans a transmissive part.
func (r *Renderer) ensureTransmissionResources() error {
	dev, label, opts := r.dev, r.label, r.opts
	var err error
	if r.transBG == nil {
		if r.transBG, err = render3d.NewTransmissionBackground(nil, dev, render3d.TransmissionBackgroundOptions{
			Label:    label + ".transmission_bg",
			Retained: opts.Retained,
			SRGB:     r.transmissionBGNeedsSRGBDecode(),
		}); err != nil {
			return fmt.Errorf("scenemodel: transmission background: %w", err)
		}
	}
	if r.transDrawLayout == nil {
		entries := []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
			{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 5, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		}
		// Bindings 6-17: base color, transmission, metallic-roughness, occlusion, emissive, and volume thickness texture and sampler pairs.
		for b := uint32(6); b < 18; b += 2 {
			entries = append(entries,
				gpu.BindGroupLayoutEntry{Binding: b, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				gpu.BindGroupLayoutEntry{Binding: b + 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			)
		}
		if r.transDrawLayout, err = dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{Label: label + ".trans.draw", Entries: entries}); err != nil {
			return fmt.Errorf("scenemodel: transmission draw layout: %w", err)
		}
	}
	if r.transMod == nil {
		fallback := r.clustered != nil && r.clustered.IsFallback()
		src := transmissiveShaderWGSLFor(fallback, opts.LinearOutput)
		if r.litDecals {
			if src, err = withSceneDecalsWGSL(src); err != nil {
				return err
			}
		}
		if r.transMod, err = gpu.CompileWGSL(src); err != nil {
			return fmt.Errorf("scenemodel: compile transmissive shader: %w", err)
		}
	}
	return nil
}

// ensureTransmissionPipeline creates the transmissive pipeline of PipelineID id (after transPipelineID) the first time a transmissive part drawn with it is planned, with the face culling, depth state and winding the same ID gives the opaque pipelines.
func (r *Renderer) ensureTransmissionPipeline(id uint32) error {
	id = transPipelineID(id)
	if int(id) >= len(r.transPipes) {
		return fmt.Errorf("scenemodel: transmissive pipeline ID %d out of range", id)
	}
	if r.transPipes[id] != nil {
		return nil
	}
	if err := r.ensureTransmissionResources(); err != nil {
		return err
	}
	cull, depth := pipelineState(int(id), r.effectiveDepthFormat())
	frontFace := gpu.FrontCCW
	if id&mirroredPipeline != 0 {
		frontFace = gpu.FrontCW
	}
	target := gpu.ColorTargetState{Format: r.effectiveColorFormat(), WriteMask: gpu.ColorWriteAll}
	if id&2 != 0 {
		target.Blend = gpu.BlendAlpha()
	}
	layouts := []*gpu.BindGroupLayout{
		render3d.CameraGroup:                 r.cam.Layout(),
		render3d.LightGroup:                  r.sceneLayout,
		render3d.PBRDrawGroup:                r.transDrawLayout,
		render3d.TransmissionBackgroundGroup: r.transBG.Layout(),
	}
	pipe, err := r.dev.CreatePipeline(nil, gpu.PipelineDesc{
		Label:         fmt.Sprintf("%s.pipeline.%d.trans", r.label, id),
		Layouts:       layouts,
		Vertex:        gpu.ShaderStage{Module: r.transMod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: r.transMod, EntryPoint: "fs_main"},
		VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout()},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: frontFace, CullMode: cull},
		DepthStencil:  depth,
		Targets:       []gpu.ColorTargetState{target},
		SampleCount:   r.opts.SampleCount,
		Retained:      r.opts.Retained,
	})
	if err != nil {
		return fmt.Errorf("scenemodel: transmissive pipeline %d: %w", id, err)
	}
	r.transPipes[id] = pipe
	return nil
}

// rebindTransPartDraw (re)creates pd's transmissive bind group when its probe textures or its material's bind group changed: the draw and probe uniforms, the probe textures, and sm's base color, transmission, metallic-roughness, occlusion and emissive textures and samplers, r.white and r.defaultSampler standing in for those sm does not have.
func (r *Renderer) rebindTransPartDraw(pd *partDraw, sm *sharedMaterial, tex0, tex1, texSky *gpu.Texture) error {
	if r.transDrawLayout == nil || sm == nil {
		return nil
	}
	if pd.transGroup != nil && pd.transGroup.Valid() && pd.transTex0 == tex0 && pd.transTex1 == tex1 && pd.transTexSky == texSky && pd.transMat == sm.group {
		return nil
	}
	entries := []gpu.BindGroupEntry{
		{Binding: 0, Buffer: pd.drawBuf, Size: sceneTransDrawUniformSize},
		{Binding: 1, Buffer: pd.probeBuf, Size: render3d.ProbeIBLUniformSize},
		{Binding: 2, Texture: tex0},
		{Binding: 3, Texture: tex1},
		{Binding: 4, Texture: texSky},
		{Binding: 5, Sampler: r.dummyCube.Sampler()},
	}
	add := func(st *sharedTexture, ss *sharedSampler) {
		tex, samp := r.white, r.defaultSampler
		if st != nil && st.gpu != nil {
			tex = st.gpu
		}
		if ss != nil && ss.gpu != nil {
			samp = ss.gpu
		}
		b := uint32(len(entries))
		entries = append(entries, gpu.BindGroupEntry{Binding: b, Texture: tex.Texture()}, gpu.BindGroupEntry{Binding: b + 1, Sampler: samp.Sampler()})
	}
	add(sm.tex, sm.sampler)
	add(sm.trans.tex, sm.trans.sampler)
	for i := range sm.maps {
		add(sm.maps[i].tex, sm.maps[i].sampler)
	}
	thickTex, thickSamp := r.white.Texture(), r.defaultSampler.Sampler()
	if sm.lobeMaps != nil && sm.lobeMaps.tex != nil && sm.lobeMaps.tex.Valid() && sm.lobeMaps.sampler != nil && sm.lobeMaps.sampler.gpu != nil {
		thickTex = sm.lobeMaps.tex
		thickSamp = sm.lobeMaps.sampler.gpu.Sampler()
	}
	b := uint32(len(entries))
	entries = append(entries,
		gpu.BindGroupEntry{Binding: b, Texture: thickTex},
		gpu.BindGroupEntry{Binding: b + 1, Sampler: thickSamp},
	)
	bg, err := r.dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{Label: r.label + ".trans.draw", Layout: r.transDrawLayout, Entries: entries})
	if err != nil {
		return err
	}
	if pd.transGroup != nil {
		_ = pd.transGroup.Close()
	}
	pd.transGroup = bg
	pd.transTex0, pd.transTex1, pd.transTexSky, pd.transMat = tex0, tex1, texSky, sm.group
	if sm.lobeMaps != nil && sm.lobeMaps.tex == thickTex {
		if sm.lobeMaps.boundTransDraws == nil {
			sm.lobeMaps.boundTransDraws = make(map[*partDraw]struct{}, 2)
		}
		sm.lobeMaps.boundTransDraws[pd] = struct{}{}
	}
	return nil
}

// ensureTransThicknessMap lazily uploads a transmissive material's linear 2D ThicknessTexture into sm.lobeMaps (which is unused by transmissive parts and automatically freed by releaseLobeMaps and Renderer.Close) and rebinds pd.transGroup when needed.
func (r *Renderer) ensureTransThicknessMap(pr *partRecord, pd *partDraw, sm *sharedMaterial) error {
	if pr == nil || pd == nil || sm == nil {
		return nil
	}
	m := &pr.part.Material
	if m.ThicknessTexture == nil || m.Volume.ThicknessFactor <= 0 {
		return nil
	}
	if sm.lobeMaps == nil || sm.lobeMaps.tex == nil || !sm.lobeMaps.tex.Valid() {
		t := m.ThicknessTexture
		img := t.Image
		if img == nil && t.KTX2 != nil {
			dec, err := ktx2.DecodeRGBA(t.KTX2.Bytes, 0)
			if err != nil {
				return fmt.Errorf("scenemodel: object %q thickness texture %s: decode KTX2: %w", pr.drawable.Object, t.Name, err)
			}
			img = dec
		}
		if img == nil || img.Bounds().Empty() {
			return fmt.Errorf("scenemodel: object %q thickness texture %s: no image", pr.drawable.Object, t.Name)
		}
		w, h := img.Bounds().Dx(), img.Bounds().Dy()
		if maxSide := int(r.dev.Limits().MaxTextureDimension2D); maxSide > 0 {
			for w > maxSide || h > maxSide {
				w, h = max(w/2, 1), max(h/2, 1)
			}
		}
		pix := lobeMapPixels(img, w, h)
		levels := uint32(1)
		if t.Mipmaps {
			levels = gpu.MaxMipLevels(uint32(w), uint32(h))
		}
		tex, err := r.dev.CreateTexture(nil, gpu.TextureDesc{
			Label:     fmt.Sprintf("%s.trans.thickness.%s", r.label, pr.drawable.Object),
			Dimension: gpu.Dim2D,
			Width:     uint32(w),
			Height:    uint32(h),
			MipLevels: levels,
			Format:    gpu.FormatRGBA8Unorm,
			Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
			Retained:  r.opts.Retained,
		})
		if err != nil {
			return fmt.Errorf("scenemodel: object %q thickness texture: %w", pr.drawable.Object, err)
		}
		chain := gpu.GenerateMipChainRGBA(&image.RGBA{Pix: pix, Stride: 4 * w, Rect: image.Rect(0, 0, w, h)}, levels)
		var bytes uint64
		for mip, mipImg := range chain {
			r.dev.WriteTextureMip(tex, uint32(mip), 0, mipImg.Pix, uint32(mipImg.Stride))
			bytes += uint64(len(mipImg.Pix))
		}
		ss, err := r.acquireSampler(t.Sampler)
		if err != nil {
			_ = tex.Close()
			return fmt.Errorf("scenemodel: object %q thickness texture %s sampler: %w", pr.drawable.Object, t.Name, err)
		}
		sm.lobeMaps = &lobeMapArray{
			tex:             tex,
			sampler:         ss,
			bytes:           bytes,
			boundTransDraws: make(map[*partDraw]struct{}, 2),
		}
		r.residentTextureBytes += bytes
	}
	if _, bound := sm.lobeMaps.boundTransDraws[pd]; !bound {
		pd.transMat = nil
		return r.rebindTransPartDraw(pd, sm, pd.transTex0, pd.transTex1, pd.transTexSky)
	}
	return nil
}

// HasTransmission reports whether the most recent Prepare or PrepareScene planned at least one visible transmissive part: a lit part whose Material.Transmission is above 0.
func (r *Renderer) HasTransmission() bool {
	return r != nil && len(r.transmissive) > 0
}

// DrawTransmissive records the transmissive parts Prepare planned into pass, back to front, and last those that do not test depth. In ShadingLit they sample bg, the opaque scene behind them, through the renderer's render3d.TransmissionBackground; with bg nil they sample what RecordTransmissionBackground recorded this frame, or a 1x1 black background when it was not called. In the other shadings they draw like opaque parts. Call it after DrawOpaque and before DrawTransparent.
func (r *Renderer) DrawTransmissive(pass *gpu.RenderPass, bg *gpu.Texture) error {
	if r == nil || pass == nil || r.cam == nil || len(r.transmissive) == 0 {
		return nil
	}
	pass.PushDebugGroup("render3d.transmissive")
	defer pass.PopDebugGroup()
	if r.activeOverrideMaterial() != nil {
		r.drawOverrideList(pass, r.transmissive, false, false)
		r.drawOverrideList(pass, r.transmissive, true, false)
		return nil
	}
	if r.shading != ShadingLit {
		r.drawList(pass, r.transmissive, false)
		r.drawList(pass, r.transmissive, true)
		return nil
	}
	if r.transBG == nil {
		return nil
	}
	if bg == nil {
		bg = r.transFrameBG
	}
	if err := r.transBG.SetTexture(r.dev, bg, r.transmissionBGNeedsSRGBDecode()); err != nil {
		return fmt.Errorf("scenemodel: transmission background: %w", err)
	}
	fc := r.activeCapture()
	pass.SetBindGroup(render3d.CameraGroup, r.cam.BindGroup())
	pass.SetBindGroup(render3d.LightGroup, r.sceneGroup)
	r.transBG.Bind(pass)
	var curPipe *gpu.Pipeline
	for _, overlays := range []bool{false, true} {
		for _, rd := range r.transmissive {
			if isOverlay(rd) != overlays {
				continue
			}
			if fc != nil && !fc.RecordDraw(r.capturedSceneDraw(rd)) {
				continue
			}
			pr := r.partRecordFor(rd.ID)
			if pr == nil || int(rd.MeshID) >= len(r.meshes) {
				continue
			}
			pd := r.partDrawFor(pr, rd)
			if int(rd.MaterialID) < len(r.materials) {
				if err := r.ensureTransThicknessMap(pr, pd, r.materials[rd.MaterialID]); err != nil {
					return err
				}
			}
			if pd.transGroup == nil {
				continue
			}
			mesh := r.meshes[rd.MeshID]
			if mesh == nil || mesh.gpu == nil {
				continue
			}
			pipe := r.transPipes[transPipelineID(rd.PipelineID)]
			if pipe == nil {
				continue
			}
			if pipe != curPipe {
				curPipe = pipe
				pass.SetPipeline(pipe)
			}
			pass.SetBindGroup(render3d.PBRDrawGroup, pd.transGroup)
			mesh.gpu.Draw(pass)
		}
	}
	return nil
}

// RecordTransmissionBackground records, into target (a *gpu.Frame or *gpu.Encoder), the background the frame's transmissive parts show through them: the sky (drawSky, or DrawSky when nil) and the opaque parts drawn into a renderer-owned color target of the viewport's size cleared to clear. Draw and DrawTransmissive with a nil background then sample it until the next Prepare. Call it after RecordShadows and before the render pass that calls Draw, when HasTransmission is true and that pass's color target cannot be copied, such as the swapchain; RecordScene and CaptureFrame call it themselves when they need it. It records nothing when no transmissive part is planned or shading is not ShadingLit. The opaque parts are drawn twice in such a frame.
func (r *Renderer) RecordTransmissionBackground(target render3d.ShadowPassTarget, clear core.Color, drawSky func(*gpu.RenderPass)) error {
	if r == nil || target == nil || r.cam == nil || !r.HasTransmission() || r.shading != ShadingLit {
		return nil
	}
	vw, vh := r.effectiveViewport()
	w, h := uint32(max(vw, 1)), uint32(max(vh, 1))
	rt := r.transPrepass
	if rt == nil || !rt.Color.Valid() || rt.Width != w || rt.Height != h {
		next, err := r.dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
			Label:       r.label + ".transmission.background",
			Width:       w,
			Height:      h,
			ColorFormat: r.effectiveColorFormat(),
			DepthFormat: r.effectiveDepthFormat(),
			SampleCount: r.opts.SampleCount,
		})
		if err != nil {
			return fmt.Errorf("scenemodel: transmission background target: %w", err)
		}
		if rt != nil {
			_ = rt.Close()
		}
		rt = next
		r.transPrepass = rt
	}
	pass := target.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "transmission.background",
		ColorAttachments: []gpu.ColorAttachment{{Texture: rt.Color, ResolveTarget: rt.Resolve, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: clear}},
		DepthStencil:     &gpu.DepthStencilAttachment{Texture: rt.Depth, DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	if pass == nil {
		return errors.New("scenemodel: failed to begin transmission background pass")
	}
	if drawSky != nil {
		drawSky(pass)
	} else {
		r.DrawSky(pass)
	}
	r.DrawOpaque(pass)
	pass.End()
	r.transFrameBG = rt.Color
	if rt.Resolve != nil {
		r.transFrameBG = rt.Resolve
	}
	return nil
}

// colorClear returns the clear color of desc's first color attachment, black when it has none.
func colorClear(desc gpu.RenderPassDesc) core.Color {
	if len(desc.ColorAttachments) > 0 {
		return desc.ColorAttachments[0].ClearColor
	}
	return core.RGB(0x000000)
}

func (r *Renderer) ensureTransSnapshot(w, h uint32, format gpu.TextureFormat) (*gpu.Texture, error) {
	if r.transSnapshot != nil && r.transSnapshot.Valid() && r.transSnapW == w && r.transSnapH == h && r.transSnapFmt == format {
		return r.transSnapshot, nil
	}
	tex, err := r.dev.CreateTexture(nil, gpu.TextureDesc{
		Label:     r.label + ".transmission.snapshot",
		Dimension: gpu.Dim2D,
		Width:     w,
		Height:    h,
		Format:    format,
		Usage:     gpu.TextureRenderAttachment | gpu.TextureSampled | gpu.TextureCopyDst,
		Retained:  r.opts.Retained,
	})
	if err != nil {
		return nil, err
	}
	if r.transSnapshot != nil {
		_ = r.transSnapshot.Close()
	}
	r.transSnapshot = tex
	r.transSnapW, r.transSnapH, r.transSnapFmt = w, h, format
	return tex, nil
}

func (r *Renderer) ensureTransCopyPipeline(format gpu.TextureFormat) error {
	var err error
	if r.transCopyLayout == nil {
		if r.transCopyLayout, err = r.dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
			Label: r.label + ".transmission.copy.layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
		}); err != nil {
			return err
		}
	}
	if r.transCopySamp == nil {
		if r.transCopySamp, err = r.dev.CreateSampler(nil, gpu.SamplerDesc{
			Label:        r.label + ".transmission.copy.sampler",
			MinFilter:    gpu.FilterNearest,
			MagFilter:    gpu.FilterNearest,
			MipmapFilter: gpu.FilterNearest,
			AddressU:     gpu.AddressClampToEdge,
			AddressV:     gpu.AddressClampToEdge,
			AddressW:     gpu.AddressClampToEdge,
			Retained:     r.opts.Retained,
		}); err != nil {
			return err
		}
	}
	if r.transCopyPipe != nil && r.transCopyFmt != format {
		_ = r.transCopyPipe.Close()
		r.transCopyPipe = nil
		r.transCopyFmt = gpu.FormatUndefined
	}
	if r.transCopyPipe == nil {
		mod, err := gpu.CompileWGSL(transSnapshotCopyWGSL)
		if err != nil {
			return err
		}
		if r.transCopyPipe, err = r.dev.CreatePipeline(nil, gpu.PipelineDesc{
			Label:     r.label + ".transmission.copy.pipeline",
			Layouts:   []*gpu.BindGroupLayout{r.transCopyLayout},
			Vertex:    gpu.ShaderStage{Module: mod, EntryPoint: "vs_copy"},
			Fragment:  gpu.ShaderStage{Module: mod, EntryPoint: "fs_copy"},
			Primitive: gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
			Targets:   []gpu.ColorTargetState{{Format: format, WriteMask: gpu.ColorWriteAll}},
			Retained:  r.opts.Retained,
		}); err != nil {
			return err
		}
		r.transCopyFmt = format
	}
	return nil
}

// copyOpaqueSnapshot copies desc's color attachment (or its resolve target) into the renderer's snapshot texture with a fullscreen render pass, so the copy runs strictly between the opaque and transmissive passes of one gpu.Encoder or gpu.Frame: NSGo runs a frame's texture copies before all its passes (https://github.com/nsgo-dev/nsgo/issues/3286), so CopyTextureToTexture would read the target before the opaque pass drew it. It returns nil when snapshotSource finds nothing to copy.
func (r *Renderer) copyOpaqueSnapshot(target render3d.ShadowPassTarget, desc gpu.RenderPassDesc) *gpu.Texture {
	src := snapshotSource(desc)
	if src == nil {
		return nil
	}
	td := src.Desc()
	snap, err := r.ensureTransSnapshot(td.Width, td.Height, td.Format)
	if err != nil {
		return nil
	}
	if err := r.ensureTransCopyPipeline(td.Format); err != nil {
		return nil
	}
	if r.transCopyGroup == nil || !r.transCopyGroup.Valid() || r.transCopySrc != src {
		bg, err := r.dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
			Label:  r.label + ".transmission.copy.group",
			Layout: r.transCopyLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Texture: src},
				{Binding: 1, Sampler: r.transCopySamp},
			},
		})
		if err != nil {
			return nil
		}
		if r.transCopyGroup != nil {
			_ = r.transCopyGroup.Close()
		}
		r.transCopyGroup = bg
		r.transCopySrc = src
	}
	pass := target.BeginRenderPass(gpu.RenderPassDesc{
		Label: "transmission.snapshot",
		ColorAttachments: []gpu.ColorAttachment{{
			Texture: snap,
			LoadOp:  gpu.LoadClear,
			StoreOp: gpu.StoreStore,
		}},
	})
	if pass == nil {
		return nil
	}
	pass.SetPipeline(r.transCopyPipe)
	pass.SetBindGroup(0, r.transCopyGroup)
	pass.Draw(3, 0)
	pass.End()
	return snap
}

// snapshotSource returns the texture copyOpaqueSnapshot copies from desc: its first color attachment's resolve target or texture, or nil when that cannot be sampled, such as the swapchain, a multisampled texture without a resolve target or a texture without gpu.TextureSampled usage.
func snapshotSource(desc gpu.RenderPassDesc) *gpu.Texture {
	if len(desc.ColorAttachments) == 0 {
		return nil
	}
	src := desc.ColorAttachments[0].Texture
	if desc.ColorAttachments[0].ResolveTarget != nil {
		src = desc.ColorAttachments[0].ResolveTarget
	}
	if src == nil || !src.Valid() {
		return nil
	}
	td := src.Desc()
	if td.Width == 0 || td.Height == 0 || td.Usage&gpu.TextureSampled == 0 || td.SampleCount > 1 {
		return nil
	}
	return src
}
