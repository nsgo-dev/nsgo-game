package render3d

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ErrInvalidSSGI is wrapped by validation and runtime errors returned by [SSGIOptions] and [SSGIPass].
var ErrInvalidSSGI = errors.New("render3d: invalid SSGI configuration")

// SSGINormalSpace identifies the coordinate space of an optional normal texture passed to [SSGIPass.Execute].
type SSGINormalSpace uint8

const (
	// SSGINormalView expects view-space unit normals encoded in [0, 1] as n*0.5+0.5 (matching [SSRPass]).
	SSGINormalView SSGINormalSpace = iota
	// SSGINormalWorld expects world-space unit normals encoded in [0, 1] as n*0.5+0.5, transformed to view space via [SSGIInput.ViewMatrix].
	SSGINormalWorld
)

// Valid reports whether s is a recognized [SSGINormalSpace].
func (s SSGINormalSpace) Valid() bool {
	return s <= SSGINormalWorld
}

// String returns a lowercase name for s ("view", "world", or "unknown").
func (s SSGINormalSpace) String() string {
	switch s {
	case SSGINormalView:
		return "view"
	case SSGINormalWorld:
		return "world"
	default:
		return "unknown"
	}
}

const (
	ssgiMinRayCount      = 2
	ssgiMaxRayCount      = 16
	ssgiDefaultRayCount  = 4
	ssgiMinMaxSteps      = 4
	ssgiMaxMaxSteps      = 64
	ssgiDefaultMaxSteps  = 16
	ssgiMaxBinarySteps   = 8
	ssgiDefaultBinSteps  = 4
	ssgiMaxDenoisePasses = 6
	ssgiDefaultDenoise   = 2

	ssgiDefaultMaxDistance   float32 = 8.0
	ssgiDefaultThickness     float32 = 0.35
	ssgiDefaultIntensity     float32 = 1.0
	ssgiDefaultBounceClamp   float32 = 4.0
	ssgiDefaultTemporalAlpha float32 = 0.15

	ssgiTraceUniformSize     = 4*64 + 4*16 // 320 bytes
	ssgiTemporalUniformSize  = 4*64 + 2*16 // 288 bytes
	ssgiDenoiseUniformSize   = 2 * 16      // 32 bytes
	ssgiCompositeUniformSize = 16          // 16 bytes
	ssgiMaxUniformSize       = ssgiTraceUniformSize

	ssgiInitialRingCap  = 64
	ssgiMaxBGCache      = 8
	ssgiResourceOwner   = "ssgi"
	ssgiGoldenRatioStep = 0.6180339887498949
)

const ssgiFullscreenVertexWGSL = `
struct SSGIFsOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_ssgi_fs(@builtin(vertex_index) vid: u32) -> SSGIFsOut {
	var out: SSGIFsOut;
	let x = select(-1.0, 3.0, vid == 1u);
	let y = select(-1.0, 3.0, vid == 2u);
	out.clip = vec4<f32>(x, y, 0.0, 1.0);
	out.uv = vec2<f32>(x * 0.5 + 0.5, 0.5 - y * 0.5);
	return out;
}
`

const ssgiTraceWGSL = ssgiFullscreenVertexWGSL + `
struct SSGITraceUniform {
	proj: mat4x4<f32>,
	inv_proj: mat4x4<f32>,
	view_mat: mat4x4<f32>,
	inv_view_mat: mat4x4<f32>,
	params0: vec4<f32>, // x=ray_count, y=max_steps, z=binary_steps, w=max_distance
	params1: vec4<f32>, // x=thickness, y=intensity, z=bounce_clamp, w=frame_jitter
	params2: vec4<f32>, // x=1/full_w, y=1/full_h, z=has_normal_tex, w=normal_is_world
	params3: vec4<f32>, // x=reversed_z (0 or 1), y=uv_snap_x, z=uv_snap_y, w=0
}

@group(0) @binding(0) var<uniform> u: SSGITraceUniform;

@group(1) @binding(0) var scene_tex: texture_2d<f32>;
@group(1) @binding(1) var depth_tex: texture_depth_2d;
@group(1) @binding(2) var normal_tex: texture_2d<f32>;
@group(1) @binding(3) var linear_samp: sampler;
@group(1) @binding(4) var nearest_samp: sampler;

struct SSGITraceOut {
	@location(0) raw_gi: vec4<f32>,
	@location(1) geo_out: vec4<f32>,
}

fn ssgi_view_pos(uv: vec2<f32>, d: f32) -> vec3<f32> {
	let ndc = vec4<f32>(uv.x * 2.0 - 1.0, 1.0 - uv.y * 2.0, d, 1.0);
	let vh = u.inv_proj * ndc;
	var w = vh.w;
	if (abs(w) < 1e-6) {
		w = 1.0;
	}
	return vh.xyz / w;
}

fn ssgi_safe_normalize(v: vec3<f32>, fallback: vec3<f32>) -> vec3<f32> {
	let l2 = dot(v, v);
	if (l2 > 1e-12 && l2 < 1e30) {
		return v / sqrt(l2);
	}
	return fallback;
}

fn ssgi_interleaved_noise(pix: vec2<f32>) -> f32 {
	return fract(52.9829189 * fract(dot(pix, vec2<f32>(0.06711056, 0.00583715))));
}

@fragment
fn fs_ssgi_trace(in: SSGIFsOut) -> SSGITraceOut {
	var out: SSGITraceOut;
	out.raw_gi = vec4<f32>(0.0, 0.0, 0.0, 0.0);
	out.geo_out = vec4<f32>(0.0, 0.0, 0.0, 0.0);

	let sample_uv = clamp(in.uv + u.params3.yz, vec2<f32>(0.0, 0.0), vec2<f32>(1.0, 1.0));
	let is_rev = u.params3.x > 0.5;
	let dC = textureSampleLevel(depth_tex, nearest_samp, sample_uv, 0);
	if (select(dC >= 0.9999, dC <= 1e-7, is_rev)) {
		return out;
	}

	let pC = ssgi_view_pos(sample_uv, dC);
	let v_len2 = dot(pC, pC);
	if (!(v_len2 > 1e-12 && v_len2 < 1e24)) {
		return out;
	}
	let v_dir = pC / sqrt(v_len2);

	var n = vec3<f32>(0.0, 0.0, 1.0);
	if (u.params2.z > 0.5) {
		let ns = textureSampleLevel(normal_tex, nearest_samp, sample_uv, 0.0).rgb;
		var raw_n = ns * 2.0 - vec3<f32>(1.0, 1.0, 1.0);
		if (u.params2.w > 0.5) {
			raw_n = (u.view_mat * vec4<f32>(raw_n, 0.0)).xyz;
		}
		n = ssgi_safe_normalize(raw_n, vec3<f32>(0.0, 0.0, 1.0));
	} else {
		let tx = u.params2.x;
		let ty = u.params2.y;
		let uvR = vec2<f32>(min(sample_uv.x + tx, 1.0), sample_uv.y);
		let uvL = vec2<f32>(max(sample_uv.x - tx, 0.0), sample_uv.y);
		let uvU = vec2<f32>(sample_uv.x, max(sample_uv.y - ty, 0.0));
		let uvD = vec2<f32>(sample_uv.x, min(sample_uv.y + ty, 1.0));

		let dR = textureSampleLevel(depth_tex, nearest_samp, uvR, 0);
		let dL = textureSampleLevel(depth_tex, nearest_samp, uvL, 0);
		let dU = textureSampleLevel(depth_tex, nearest_samp, uvU, 0);
		let dD = textureSampleLevel(depth_tex, nearest_samp, uvD, 0);

		let rSky = select(dR >= 0.9999, dR <= 1e-7, is_rev);
		let lSky = select(dL >= 0.9999, dL <= 1e-7, is_rev);
		let uSky = select(dU >= 0.9999, dU <= 1e-7, is_rev);
		let dSky = select(dD >= 0.9999, dD <= 1e-7, is_rev);

		var dx = vec3<f32>(1.0, 0.0, 0.0);
		if (!rSky && !lSky) {
			let pR = ssgi_view_pos(uvR, dR);
			let pL = ssgi_view_pos(uvL, dL);
			dx = pR - pC;
			if (abs(pC.z - pL.z) < abs(pR.z - pC.z)) {
				dx = pC - pL;
			}
		} else if (!rSky) {
			dx = ssgi_view_pos(uvR, dR) - pC;
		} else if (!lSky) {
			dx = pC - ssgi_view_pos(uvL, dL);
		}

		var dy = vec3<f32>(0.0, 1.0, 0.0);
		if (!uSky && !dSky) {
			let pU = ssgi_view_pos(uvU, dU);
			let pD = ssgi_view_pos(uvD, dD);
			dy = pU - pC;
			if (abs(pC.z - pD.z) < abs(pU.z - pC.z)) {
				dy = pC - pD;
			}
		} else if (!uSky) {
			dy = ssgi_view_pos(uvU, dU) - pC;
		} else if (!dSky) {
			dy = pC - ssgi_view_pos(uvD, dD);
		}

		n = ssgi_safe_normalize(cross(dx, dy), vec3<f32>(0.0, 0.0, 1.0));
	}

	if (dot(n, v_dir) > 0.0) {
		n = -n;
	}

	let world_n = ssgi_safe_normalize((u.inv_view_mat * vec4<f32>(n, 0.0)).xyz, vec3<f32>(0.0, 1.0, 0.0));
	let view_depth = max(-pC.z, 1e-4);
	out.geo_out = vec4<f32>(world_n, view_depth);

	var up = vec3<f32>(0.0, 1.0, 0.0);
	if (abs(n.y) > 0.92) {
		up = vec3<f32>(1.0, 0.0, 0.0);
	}
	let tangent = ssgi_safe_normalize(cross(up, n), vec3<f32>(1.0, 0.0, 0.0));
	let bitangent = cross(n, tangent);

	let ray_count = i32(u.params0.x + 0.5);
	let max_steps = i32(u.params0.y + 0.5);
	let bin_steps = i32(u.params0.z + 0.5);
	let max_dist = max(u.params0.w, 0.05);
	let thickness = max(u.params1.x, 0.02);
	let intensity = max(u.params1.y, 0.0);
	let bounce_clamp = max(u.params1.z, 0.05);
	let frame_jitter = u.params1.w;

	let pix_noise = ssgi_interleaved_noise(in.clip.xy);
	let origin_bias = max(thickness * 0.12, view_depth * 0.005 + 0.015);
	let ray_origin = pC + n * origin_bias;
	let min_uv_sep = max(u.params2.x, u.params2.y) * 0.65;

	var rad_sum = vec3<f32>(0.0, 0.0, 0.0);
	var hit_count: f32 = 0.0;
	let inv_rays = 1.0 / max(f32(ray_count), 1.0);
	let inv_steps = 1.0 / max(f32(max_steps), 1.0);

	for (var r: i32 = 0; r < 16; r = r + 1) {
		if (r >= ray_count) {
			break;
		}
		let fr = f32(r);
		let phi = 6.2831853 * fract(pix_noise + frame_jitter + fr * 0.61803399);
		let u1_j = fract(pix_noise * 7.31 + frame_jitter * 1.32471796 + fr * 0.38196601) - 0.5;
		let u1 = clamp((fr + 0.5 + 0.45 * u1_j) * inv_rays, 0.04, 0.96);
		let cos_theta = clamp(sqrt(max(0.0, 1.0 - u1)), 0.18, 0.995);
		let sin_theta = sqrt(max(0.0, 1.0 - cos_theta * cos_theta));

		let r_local = vec3<f32>(cos(phi) * sin_theta, sin(phi) * sin_theta, cos_theta);
		let ray_dir = ssgi_safe_normalize(
			tangent * r_local.x + bitangent * r_local.y + n * r_local.z,
			n,
		);
		let step_j = fract(pix_noise * 3.17 + fr * 0.75487766 + frame_jitter);

		var prev_t: f32 = 0.0;
		for (var s: i32 = 0; s < 64; s = s + 1) {
			if (s >= max_steps) {
				break;
			}
			let frac = clamp((f32(s) + 0.3 + 0.7 * step_j) * inv_steps, 0.005, 1.0);
			let t = max_dist * (0.25 * frac + 0.75 * frac * frac);
			let spos = ray_origin + ray_dir * t;
			let clip = u.proj * vec4<f32>(spos, 1.0);
			if (!(clip.w > 0.0001)) {
				break;
			}
			let ndc = clip.xyz / clip.w;
			let suv = vec2<f32>(ndc.x * 0.5 + 0.5, 0.5 - ndc.y * 0.5);
			if (suv.x < 0.0 || suv.x > 1.0 || suv.y < 0.0 || suv.y > 1.0) {
				break;
			}
			let uv_delta = suv - sample_uv;
			if (dot(uv_delta, uv_delta) < min_uv_sep * min_uv_sep) {
				prev_t = t;
				continue;
			}

			let sd = textureSampleLevel(depth_tex, nearest_samp, suv, 0);
			if (select((sd < 0.9999), sd > 1e-7, is_rev)) {
				let scene_pos = ssgi_view_pos(suv, sd);
				let diff = scene_pos.z - spos.z;
				let step_span = max(t - prev_t, 0.04);
				let thick_eff = max(thickness, abs(scene_pos.z) * 0.03);
				let bracket = max(thick_eff * 2.0, step_span * 1.75);

				if (diff >= 0.0 && diff <= bracket) {
					var lo = prev_t;
					var hi = t;
					var best_uv = suv;
					var best_t = t;
					var best_diff = diff;

					for (var b: i32 = 0; b < 8; b = b + 1) {
						if (b >= bin_steps) {
							break;
						}
						let mid = 0.5 * (lo + hi);
						let mpos = ray_origin + ray_dir * mid;
						let mclip = u.proj * vec4<f32>(mpos, 1.0);
						if (!(mclip.w > 0.0001)) {
							lo = mid;
							continue;
						}
						let mndc = mclip.xyz / mclip.w;
						let muv = vec2<f32>(mndc.x * 0.5 + 0.5, 0.5 - mndc.y * 0.5);
						if (muv.x < 0.0 || muv.x > 1.0 || muv.y < 0.0 || muv.y > 1.0) {
							hi = mid;
							continue;
						}
						let md = textureSampleLevel(depth_tex, nearest_samp, muv, 0);
						if (select((md < 0.9999), md > 1e-7, is_rev)) {
							let mscene = ssgi_view_pos(muv, md);
							let mdiff = mscene.z - mpos.z;
							if (mdiff >= 0.0) {
								hi = mid;
								best_uv = muv;
								best_t = mid;
								best_diff = mdiff;
							} else {
								lo = mid;
							}
						} else {
							lo = mid;
						}
					}

					if (best_diff >= 0.0 && best_diff <= max(thick_eff * 1.6, 0.05)) {
						var hit_rgb = textureSampleLevel(scene_tex, linear_samp, best_uv, 0.0).rgb;
						// Scrub NaN/Inf from HDR scene color before clamping so temporal history is never poisoned.
						let max_c = max(hit_rgb.r, max(hit_rgb.g, hit_rgb.b));
						let min_c = min(hit_rgb.r, min(hit_rgb.g, hit_rgb.b));
						if (!(max_c >= 0.0 && max_c < 1e20 && min_c > -1e20)) {
							hit_rgb = vec3<f32>(0.0, 0.0, 0.0);
						} else {
							hit_rgb = max(hit_rgb, vec3<f32>(0.0, 0.0, 0.0));
							let pos_max = max(hit_rgb.r, max(hit_rgb.g, hit_rgb.b));
							if (pos_max > bounce_clamp && pos_max > 1e-6) {
								hit_rgb = hit_rgb * (bounce_clamp / pos_max);
							}
						}
						let edge_x = smoothstep(0.0, 0.05, best_uv.x) * (1.0 - smoothstep(0.95, 1.0, best_uv.x));
						let edge_y = smoothstep(0.0, 0.05, best_uv.y) * (1.0 - smoothstep(0.95, 1.0, best_uv.y));
						let dist_norm = clamp(best_t / max_dist, 0.0, 1.0);
						let dist_fade = 1.0 - smoothstep(0.7, 1.0, dist_norm);
						let w = edge_x * edge_y * dist_fade;
						rad_sum = rad_sum + hit_rgb * w;
						hit_count = hit_count + 1.0;
						break;
					}
				}
			}
			prev_t = t;
		}
	}

	let irradiance = (rad_sum * inv_rays) * intensity;
	out.raw_gi = vec4<f32>(irradiance, hit_count * inv_rays);
	return out;
}
`

const ssgiTemporalWGSL = ssgiFullscreenVertexWGSL + `
struct SSGITemporalUniform {
	inv_proj: mat4x4<f32>,
	inv_view: mat4x4<f32>,
	prev_view: mat4x4<f32>,
	prev_view_proj: mat4x4<f32>,
	params0: vec4<f32>, // x=alpha, y=has_history, z=has_velocity, w=reversed_z
	params1: vec4<f32>, // x=1/trace_w, y=1/trace_h, z=max_gi_bound (BounceClamp*max(Intensity,1)), w=uv_snap_packed
}

@group(0) @binding(0) var<uniform> u: SSGITemporalUniform;

@group(1) @binding(0) var raw_gi_tex: texture_2d<f32>;
@group(1) @binding(1) var history_tex: texture_2d<f32>;
@group(1) @binding(2) var cur_geo_tex: texture_2d<f32>;
@group(1) @binding(3) var prev_geo_tex: texture_2d<f32>;
@group(1) @binding(4) var depth_tex: texture_depth_2d;
@group(1) @binding(5) var velocity_tex: texture_2d<f32>;
@group(1) @binding(6) var linear_samp: sampler;
@group(1) @binding(7) var nearest_samp: sampler;

fn ssgi_t_view_pos(uv: vec2<f32>, d: f32) -> vec3<f32> {
	let ndc = vec4<f32>(uv.x * 2.0 - 1.0, 1.0 - uv.y * 2.0, d, 1.0);
	let vh = u.inv_proj * ndc;
	var w = vh.w;
	if (abs(w) < 1e-6) {
		w = 1.0;
	}
	return vh.xyz / w;
}

@fragment
fn fs_ssgi_temporal(in: SSGIFsOut) -> @location(0) vec4<f32> {
	let cur_raw = textureSampleLevel(raw_gi_tex, nearest_samp, in.uv, 0.0);
	let cur_geo = textureSampleLevel(cur_geo_tex, nearest_samp, in.uv, 0.0);
	if (cur_geo.a <= 1e-5 || u.params0.y < 0.5 || u.params0.x >= 0.9999) {
		return cur_raw;
	}

	let is_rev = u.params0.w > 0.5;
	let half_snap = select(vec2<f32>(0.0, 0.0), vec2<f32>(-0.25 * u.params1.x, -0.25 * u.params1.y), u.params1.w > 0.5);
	let full_uv = clamp(in.uv + half_snap, vec2<f32>(0.0, 0.0), vec2<f32>(1.0, 1.0));
	let dC = textureSampleLevel(depth_tex, nearest_samp, full_uv, 0);
	if (select(dC >= 0.9999, dC <= 1e-7, is_rev)) {
		return cur_raw;
	}

	let pC = ssgi_t_view_pos(full_uv, dC);
	let world_pos = (u.inv_view * vec4<f32>(pC, 1.0)).xyz;
	let prev_view_pos = (u.prev_view * vec4<f32>(world_pos, 1.0)).xyz;
	let expected_prev_depth = max(-prev_view_pos.z, 1e-4);

	var prev_uv = in.uv;
	if (u.params0.z > 0.5) {
		let vel = textureSampleLevel(velocity_tex, nearest_samp, full_uv, 0.0).xy;
		prev_uv = in.uv - vel;
	} else {
		let prev_clip = u.prev_view_proj * vec4<f32>(world_pos, 1.0);
		if (!(prev_clip.w > 0.0001)) {
			return cur_raw;
		}
		let prev_ndc = prev_clip.xyz / prev_clip.w;
		prev_uv = vec2<f32>(prev_ndc.x * 0.5 + 0.5, 0.5 - prev_ndc.y * 0.5) - half_snap;
	}

	if (prev_uv.x < 0.0 || prev_uv.x > 1.0 || prev_uv.y < 0.0 || prev_uv.y > 1.0) {
		return cur_raw;
	}

	let prev_geo = textureSampleLevel(prev_geo_tex, nearest_samp, prev_uv, 0.0);
	if (prev_geo.a <= 1e-5) {
		return cur_raw;
	}

	// Depth and normal disocclusion rejection.
	let rel_dz = abs(expected_prev_depth - prev_geo.a) / max(expected_prev_depth, 0.1);
	let ndot = dot(cur_geo.rgb, prev_geo.rgb);
	if (rel_dz > 0.15 || ndot < 0.8) {
		return cur_raw;
	}

	// 3x3 neighborhood variance clamping to suppress ghosting when lights or colors move.
	let tx = u.params1.x;
	let ty = u.params1.y;
	var m1 = vec3<f32>(0.0, 0.0, 0.0);
	var m2 = vec3<f32>(0.0, 0.0, 0.0);
	for (var dy: i32 = -1; dy <= 1; dy = dy + 1) {
		for (var dx: i32 = -1; dx <= 1; dx = dx + 1) {
			let suv = clamp(in.uv + vec2<f32>(f32(dx) * tx, f32(dy) * ty), vec2<f32>(0.0, 0.0), vec2<f32>(1.0, 1.0));
			let sc = textureSampleLevel(raw_gi_tex, nearest_samp, suv, 0.0).rgb;
			m1 = m1 + sc;
			m2 = m2 + sc * sc;
		}
	}
	let mean = m1 * (1.0 / 9.0);
	let variance = max(m2 * (1.0 / 9.0) - mean * mean, vec3<f32>(0.0, 0.0, 0.0));
	let sigma = max(sqrt(variance) * 1.75, vec3<f32>(0.02, 0.02, 0.02));
	let max_bound = max(u.params1.z * 2.0, 0.1);
	let max_vec = vec3<f32>(max_bound, max_bound, max_bound);
	let clamp_lo = clamp(mean - sigma, vec3<f32>(0.0, 0.0, 0.0), max_vec);
	let clamp_hi = max(clamp_lo, min(max_vec, mean + sigma));

	let hist = textureSampleLevel(history_tex, linear_samp, prev_uv, 0.0);
	let clamped_hist = clamp(hist.rgb, clamp_lo, clamp_hi);
	let alpha = clamp(u.params0.x, 0.01, 1.0);
	let blended = mix(clamped_hist, cur_raw.rgb, alpha);
	return vec4<f32>(blended, mix(hist.a, cur_raw.a, alpha));
}
`

const ssgiDenoiseWGSL = ssgiFullscreenVertexWGSL + `
struct SSGIDenoiseUniform {
	params0: vec4<f32>, // x=step/w, y=step/h, z=depth_sigma, w=luma_sigma
	params1: vec4<f32>, // reserved
}

@group(0) @binding(0) var<uniform> u: SSGIDenoiseUniform;

@group(1) @binding(0) var gi_tex: texture_2d<f32>;
@group(1) @binding(1) var geo_tex: texture_2d<f32>;
@group(1) @binding(2) var nearest_samp: sampler;

fn ssgi_luma(c: vec3<f32>) -> f32 {
	return dot(c, vec3<f32>(0.2126, 0.7152, 0.0722));
}

fn ssgi_kernel_w(d: i32) -> f32 {
	if (d == 0) {
		return 0.5;
	}
	return 0.25;
}

@fragment
fn fs_ssgi_denoise(in: SSGIFsOut) -> @location(0) vec4<f32> {
	let center_gi = textureSampleLevel(gi_tex, nearest_samp, in.uv, 0.0);
	let center_geo = textureSampleLevel(geo_tex, nearest_samp, in.uv, 0.0);
	if (center_geo.a <= 1e-5) {
		return center_gi;
	}

	let center_n = center_geo.rgb;
	let center_z = center_geo.a;
	let center_luma = ssgi_luma(center_gi.rgb);
	let depth_sigma = max(u.params0.z * max(center_z, 0.1), 0.01);
	let luma_sigma = max(u.params0.w, 0.05);
	let step_uv = u.params0.xy;

	var acc = vec4<f32>(0.0, 0.0, 0.0, 0.0);
	var wsum: f32 = 0.0;

	for (var dy: i32 = -1; dy <= 1; dy = dy + 1) {
		let wy = ssgi_kernel_w(dy);
		for (var dx: i32 = -1; dx <= 1; dx = dx + 1) {
			let wx = ssgi_kernel_w(dx);
			let suv = clamp(in.uv + vec2<f32>(f32(dx) * step_uv.x, f32(dy) * step_uv.y), vec2<f32>(0.0, 0.0), vec2<f32>(1.0, 1.0));
			let s_geo = textureSampleLevel(geo_tex, nearest_samp, suv, 0.0);
			if (s_geo.a <= 1e-5) {
				continue;
			}
			let s_gi = textureSampleLevel(gi_tex, nearest_samp, suv, 0.0);

			let dz = abs(center_z - s_geo.a) / depth_sigma;
			let w_z = 1.0 / (1.0 + dz * dz);

			let nd = clamp(dot(center_n, s_geo.rgb), 0.0, 1.0);
			let nd2 = nd * nd;
			let nd4 = nd2 * nd2;
			let nd8 = nd4 * nd4;
			let w_n = nd8 * nd8;

			let dl = abs(center_luma - ssgi_luma(s_gi.rgb)) / luma_sigma;
			let w_c = 1.0 / (1.0 + dl * dl);

			let w = wx * wy * w_z * w_n * w_c;
			acc = acc + s_gi * w;
			wsum = wsum + w;
		}
	}

	if (wsum > 1e-6) {
		return acc / wsum;
	}
	return center_gi;
}
`

const ssgiCompositeWGSL = ssgiFullscreenVertexWGSL + `
struct SSGICompositeUniform {
	params: vec4<f32>, // x=has_albedo (0 or 1), y=scale, z=0, w=0
}

@group(0) @binding(0) var<uniform> u: SSGICompositeUniform;

@group(1) @binding(0) var scene_tex: texture_2d<f32>;
@group(1) @binding(1) var gi_tex: texture_2d<f32>;
@group(1) @binding(2) var albedo_tex: texture_2d<f32>;
@group(1) @binding(3) var linear_samp: sampler;

@fragment
fn fs_ssgi_composite(in: SSGIFsOut) -> @location(0) vec4<f32> {
	let scene = textureSampleLevel(scene_tex, linear_samp, in.uv, 0.0);
	let gi = textureSampleLevel(gi_tex, linear_samp, in.uv, 0.0).rgb * u.params.y;
	var albedo = vec3<f32>(1.0, 1.0, 1.0);
	if (u.params.x > 0.5) {
		albedo = textureSampleLevel(albedo_tex, linear_samp, in.uv, 0.0).rgb;
	}
	return vec4<f32>(scene.rgb + gi * albedo, scene.a);
}
`

type ssgiShaderCache struct {
	once    sync.Once
	err     error
	trace   *gpu.ShaderModule
	temp    *gpu.ShaderModule
	denoise *gpu.ShaderModule
	comp    *gpu.ShaderModule
}

var ssgiShaders ssgiShaderCache

func getSSGIShaders() (*gpu.ShaderModule, *gpu.ShaderModule, *gpu.ShaderModule, *gpu.ShaderModule, error) {
	ssgiShaders.once.Do(func() {
		var err error
		if ssgiShaders.trace, err = gpu.CompileShader(gpu.ShaderDesc{
			Label:  "render3d.ssgi.trace",
			Source: ssgiTraceWGSL,
		}); err != nil {
			ssgiShaders.err = fmt.Errorf("render3d: compile ssgi trace shader: %w", err)
			return
		}
		if ssgiShaders.temp, err = gpu.CompileShader(gpu.ShaderDesc{
			Label:  "render3d.ssgi.temporal",
			Source: ssgiTemporalWGSL,
		}); err != nil {
			ssgiShaders.err = fmt.Errorf("render3d: compile ssgi temporal shader: %w", err)
			return
		}
		if ssgiShaders.denoise, err = gpu.CompileShader(gpu.ShaderDesc{
			Label:  "render3d.ssgi.denoise",
			Source: ssgiDenoiseWGSL,
		}); err != nil {
			ssgiShaders.err = fmt.Errorf("render3d: compile ssgi denoise shader: %w", err)
			return
		}
		if ssgiShaders.comp, err = gpu.CompileShader(gpu.ShaderDesc{
			Label:  "render3d.ssgi.composite",
			Source: ssgiCompositeWGSL,
		}); err != nil {
			ssgiShaders.err = fmt.Errorf("render3d: compile ssgi composite shader: %w", err)
			return
		}
	})
	if ssgiShaders.err != nil {
		return nil, nil, nil, nil, ssgiShaders.err
	}
	return ssgiShaders.trace, ssgiShaders.temp, ssgiShaders.denoise, ssgiShaders.comp, nil
}

// SSGIOptions configures [NewSSGIPass].
type SSGIOptions struct {
	// Label prefixes GPU resource names in capture tools. Defaults to "render3d.ssgi".
	Label string
	// Width and Height are the full-resolution input scene dimensions in pixels (both > 0).
	Width  uint32
	Height uint32
	// HalfResolution runs hemisphere ray marching, temporal accumulation, and spatial
	// denoising at half width/height (1/4 pixel count) and upsamples bilinearly during
	// [SSGIPass.Composite]. [DefaultSSGIOptions] enables HalfResolution.
	HalfResolution bool
	// RayCount is the number of cosine-weighted hemisphere rays per pixel in [2, 16].
	// Zero defaults to 4.
	RayCount int
	// MaxSteps is the number of linear screen-space march steps per ray in [4, 64].
	// Zero defaults to 16.
	MaxSteps int
	// BinarySteps is the number of binary refinement steps performed after a depth crossing
	// in [1, 8]. Zero defaults to 4.
	BinarySteps int
	// MaxDistance is the maximum view-space ray length in world units (> 0).
	// Zero defaults to 8.0.
	MaxDistance float32
	// Thickness is the view-space surface thickness behind the depth buffer accepted as a hit (> 0).
	// Zero defaults to 0.35.
	Thickness float32
	// Intensity scales the output indirect bounce irradiance (> 0). Zero defaults to 1.0.
	Intensity float32
	// BounceClamp clamps per-ray sampled radiance (preserving hue) to suppress fireflies (> 0).
	// Zero defaults to 4.0.
	BounceClamp float32
	// TemporalAlpha is the steady-state exponential temporal blend factor in (0, 1].
	// Zero defaults to 0.15; 1.0 disables temporal blending (100% current frame).
	TemporalAlpha float32
	// DenoisePasses is the number of edge-preserving à-trous spatial denoise iterations in [0, 6].
	// Zero disables spatial denoising; [DefaultSSGIOptions] sets 2.
	DenoisePasses int
	// NormalSpace specifies whether optional [SSGIInput.Normal] stores view-space
	// ([SSGINormalView], default) or world-space ([SSGINormalWorld]) normals.
	NormalSpace SSGINormalSpace
	// ReversedZ configures reversed-Z depth buffers ([1, 0], sky at 0.0).
	ReversedZ bool
	// OutputFormat sets the GI irradiance texture format. Zero defaults to [gpu.FormatRGBA16Float].
	OutputFormat gpu.TextureFormat
	// Retained opts GPU resources into automatic recreation across device loss.
	Retained bool
}

// DefaultSSGIOptions returns balanced real-time SSGI defaults for a width x height viewport.
func DefaultSSGIOptions(width, height uint32) SSGIOptions {
	return SSGIOptions{
		Width:          width,
		Height:         height,
		HalfResolution: true,
		RayCount:       ssgiDefaultRayCount,
		MaxSteps:       ssgiDefaultMaxSteps,
		BinarySteps:    ssgiDefaultBinSteps,
		MaxDistance:    ssgiDefaultMaxDistance,
		Thickness:      ssgiDefaultThickness,
		Intensity:      ssgiDefaultIntensity,
		BounceClamp:    ssgiDefaultBounceClamp,
		TemporalAlpha:  ssgiDefaultTemporalAlpha,
		DenoisePasses:  ssgiDefaultDenoise,
		NormalSpace:    SSGINormalView,
		OutputFormat:   gpu.FormatRGBA16Float,
	}
}

// Validate checks that every field of o is finite and within its valid range.
// Every returned error wraps [ErrInvalidSSGI].
func (o SSGIOptions) Validate() error {
	if o.Width == 0 || o.Height == 0 {
		return fmt.Errorf("%w: dimensions %dx%d must be positive", ErrInvalidSSGI, o.Width, o.Height)
	}
	if o.RayCount != 0 && (o.RayCount < ssgiMinRayCount || o.RayCount > ssgiMaxRayCount) {
		return fmt.Errorf("%w: RayCount %d must be 0 or in [%d, %d]", ErrInvalidSSGI, o.RayCount, ssgiMinRayCount, ssgiMaxRayCount)
	}
	if o.MaxSteps != 0 && (o.MaxSteps < ssgiMinMaxSteps || o.MaxSteps > ssgiMaxMaxSteps) {
		return fmt.Errorf("%w: MaxSteps %d must be 0 or in [%d, %d]", ErrInvalidSSGI, o.MaxSteps, ssgiMinMaxSteps, ssgiMaxMaxSteps)
	}
	if o.BinarySteps < 0 || o.BinarySteps > ssgiMaxBinarySteps {
		return fmt.Errorf("%w: BinarySteps %d must be in [0, %d]", ErrInvalidSSGI, o.BinarySteps, ssgiMaxBinarySteps)
	}
	if !finite(o.MaxDistance) || o.MaxDistance < 0 {
		return fmt.Errorf("%w: MaxDistance %v must be finite and >= 0", ErrInvalidSSGI, o.MaxDistance)
	}
	if !finite(o.Thickness) || o.Thickness < 0 {
		return fmt.Errorf("%w: Thickness %v must be finite and >= 0", ErrInvalidSSGI, o.Thickness)
	}
	if !finite(o.Intensity) || o.Intensity < 0 {
		return fmt.Errorf("%w: Intensity %v must be finite and >= 0", ErrInvalidSSGI, o.Intensity)
	}
	if !finite(o.BounceClamp) || o.BounceClamp < 0 {
		return fmt.Errorf("%w: BounceClamp %v must be finite and >= 0", ErrInvalidSSGI, o.BounceClamp)
	}
	if !finite(o.TemporalAlpha) || o.TemporalAlpha < 0 || o.TemporalAlpha > 1 {
		return fmt.Errorf("%w: TemporalAlpha %v must be finite and in [0, 1]", ErrInvalidSSGI, o.TemporalAlpha)
	}
	if o.DenoisePasses < 0 || o.DenoisePasses > ssgiMaxDenoisePasses {
		return fmt.Errorf("%w: DenoisePasses %d must be in [0, %d]", ErrInvalidSSGI, o.DenoisePasses, ssgiMaxDenoisePasses)
	}
	if !o.NormalSpace.Valid() {
		return fmt.Errorf("%w: invalid NormalSpace %d", ErrInvalidSSGI, o.NormalSpace)
	}
	if o.OutputFormat != gpu.FormatUndefined {
		if o.OutputFormat.IsDepthStencil() || o.OutputFormat.IsCompressed() || o.OutputFormat.IsSRGB() {
			return fmt.Errorf("%w: unsupported OutputFormat %s (must be a linear renderable color format)", ErrInvalidSSGI, o.OutputFormat)
		}
	}
	return nil
}

func (o SSGIOptions) normalized() SSGIOptions {
	if o.Label == "" {
		o.Label = "render3d.ssgi"
	}
	if o.RayCount == 0 {
		o.RayCount = ssgiDefaultRayCount
	}
	if o.MaxSteps == 0 {
		o.MaxSteps = ssgiDefaultMaxSteps
	}
	if o.BinarySteps == 0 {
		o.BinarySteps = ssgiDefaultBinSteps
	}
	if o.MaxDistance == 0 {
		o.MaxDistance = ssgiDefaultMaxDistance
	}
	if o.Thickness == 0 {
		o.Thickness = ssgiDefaultThickness
	}
	if o.Intensity == 0 {
		o.Intensity = ssgiDefaultIntensity
	}
	if o.BounceClamp == 0 {
		o.BounceClamp = ssgiDefaultBounceClamp
	}
	if o.TemporalAlpha == 0 {
		o.TemporalAlpha = ssgiDefaultTemporalAlpha
	}
	if o.OutputFormat == gpu.FormatUndefined {
		o.OutputFormat = gpu.FormatRGBA16Float
	}
	return o
}

func ssgiTraceSizeFor(w, h uint32, half bool) (uint32, uint32) {
	if half {
		return max(w/2, 1), max(h/2, 1)
	}
	return w, h
}

// SSGIInput supplies per-frame scene buffers and camera matrices to [SSGIPass.Execute].
type SSGIInput struct {
	// SceneColor is the linear/HDR scene color texture (required; must match pass Width x Height).
	SceneColor *gpu.Texture
	// Depth is the scene depth texture (required; must match pass Width x Height).
	Depth *gpu.Texture
	// Normal is an optional normal texture (view-space or world-space per [SSGIOptions.NormalSpace],
	// encoded as n*0.5+0.5). When nil, view-space normals are reconstructed from Depth derivatives.
	Normal *gpu.Texture
	// Velocity is an optional 2D screen-space velocity texture storing UV delta (currUV - prevUV)
	// in .xy. When nil, temporal reprojection falls back to camera reprojection using PrevViewProj.
	Velocity *gpu.Texture
	// ViewMatrix is the camera view matrix (world -> view). Zero defaults to identity.
	ViewMatrix math3d.Mat4
	// ProjMatrix is the camera [0, 1] NDC depth projection matrix (standard-Z or reversed-Z).
	// When zero, a 60-degree fallback perspective matching pass aspect and ReversedZ is used.
	ProjMatrix math3d.Mat4
	// InvProjMatrix optionally supplies ProjMatrix.Inverse(); computed automatically when zero.
	InvProjMatrix math3d.Mat4
	// PrevViewProj optionally overrides the previous frame's Proj * View matrix for camera
	// reprojection when Velocity is nil. When zero, the previous Execute's ViewProj is reused.
	PrevViewProj math3d.Mat4
	// PrevViewMatrix optionally overrides the previous frame's view matrix for disocclusion depth
	// checks. When zero, the previous Execute's ViewMatrix is reused.
	PrevViewMatrix math3d.Mat4
	// ResetHistory forces temporal history rejection for this frame (e.g. on a camera cut).
	ResetHistory bool
}

type ssgiTargets struct {
	scope      *core.Scope
	width      uint32
	height     uint32
	rawGI      *gpu.Texture
	geo        [2]*gpu.Texture
	history    [2]*gpu.Texture
	denoise    [2]*gpu.Texture
	denoiseBG  [2][3]*gpu.BindGroup // [geoIdx][0=from history, 1=from denoise[0], 2=from denoise[1]]
	tracked    trackedResourceSet
	hasTargets bool
}

func (t *ssgiTargets) closeAll() {
	if t == nil || !t.hasTargets {
		return
	}
	t.hasTargets = false
	for g := range 2 {
		for k := range 3 {
			if t.denoiseBG[g][k] != nil {
				_ = t.denoiseBG[g][k].Close()
				t.denoiseBG[g][k] = nil
			}
		}
	}
	_ = postCloseAll(
		t.rawGI,
		t.geo[0], t.geo[1],
		t.history[0], t.history[1],
		t.denoise[0], t.denoise[1],
	)
	t.rawGI = nil
	t.geo = [2]*gpu.Texture{}
	t.history = [2]*gpu.Texture{}
	t.denoise = [2]*gpu.Texture{}
	t.tracked.release()
	disposeScope(t.scope)
	t.scope = nil
}

type ssgiRetiredRing struct {
	scope   *core.Scope
	buf     *gpu.Buffer
	group   *gpu.BindGroup
	trackID uint64
}

type ssgiRetiredBG struct {
	scope *core.Scope
	group *gpu.BindGroup
}

type ssgiTraceBGEntry struct {
	scene  *gpu.Texture
	depth  *gpu.Texture
	normal *gpu.Texture
	epoch  uint32
	scope  *core.Scope
	group  *gpu.BindGroup
}

type ssgiTemporalBGEntry struct {
	histIdx  int
	depth    *gpu.Texture
	velocity *gpu.Texture
	epoch    uint32
	scope    *core.Scope
	group    *gpu.BindGroup
}

type ssgiCompBGEntry struct {
	scene  *gpu.Texture
	gi     *gpu.Texture
	albedo *gpu.Texture
	epoch  uint32
	scope  *core.Scope
	group  *gpu.BindGroup
}

type ssgiCompPipeEntry struct {
	format gpu.TextureFormat
	pipe   *gpu.Pipeline
}

// SSGIPass computes real-time Screen-Space Global Illumination (SSGI) via cosine-weighted
// hemisphere ray marching, spatiotemporal reprojection with neighborhood clamping and
// depth/normal disocclusion rejection, and edge-preserving à-trous spatial denoising (#4309).
//
// Call [SSGIPass.BeginFrame] once per submitted frame to reset the dynamic uniform ring and
// release retired GPU objects cleanly after encoder submission.
type SSGIPass struct {
	cx        *core.Scope
	baseScope *core.Scope
	dev       *gpu.Device
	opts      SSGIOptions
	closed    bool

	linearSamp       *gpu.Sampler
	nearestSamp      *gpu.Sampler
	fallbackNormal   *gpu.Texture
	fallbackVelocity *gpu.Texture
	fallbackWhite    *gpu.Texture
	fallbackBlack    *gpu.Texture
	baseTracked      trackedResourceSet

	uniLayout      *gpu.BindGroupLayout
	traceLayout    *gpu.BindGroupLayout
	temporalLayout *gpu.BindGroupLayout
	denoiseLayout  *gpu.BindGroupLayout
	compLayout     *gpu.BindGroupLayout

	tracePipe    *gpu.Pipeline
	temporalPipe *gpu.Pipeline
	denoisePipe  *gpu.Pipeline
	compMod      *gpu.ShaderModule
	compPipes    []ssgiCompPipeEntry

	ringScope    *core.Scope
	ringBuf      *gpu.Buffer
	ringGroup    *gpu.BindGroup
	ringTrackID  uint64
	ringStride   uint64
	ringCap      int
	ringCursor   int
	ringEpoch    uint32
	ringShadow   []byte
	ringUploaded []bool

	targets *ssgiTargets

	traceCache    []ssgiTraceBGEntry
	temporalCache []ssgiTemporalBGEntry
	compCache     []ssgiCompBGEntry

	retiredRings   []ssgiRetiredRing
	retiredTargets []*ssgiTargets
	retiredBGs     []ssgiRetiredBG

	historyIdx    int
	historyValid  bool
	hasOutput     bool
	historyAge    uint64
	frameCount    uint64
	outputTex     *gpu.Texture
	hasPrevCamera bool
	prevView      math3d.Mat4
	prevViewProj  math3d.Mat4

	traceAtt     [2]gpu.ColorAttachment
	singleAtt    [1]gpu.ColorAttachment
	dynOff       [1]uint32
	uniScratch   [ssgiMaxUniformSize]byte
	traceLabel   string
	tempLabel    string
	denoiseLabel string
	compLabel    string
}

func ssgiRunInScope(s *core.Scope, fn func()) {
	if s != nil {
		s.Run(fn)
		return
	}
	fn()
}

func ssgiChildScope(parent *core.Scope) *core.Scope {
	if parent == nil {
		return nil
	}
	var child *core.Scope
	parent.Run(func() {
		child = parent.Child()
	})
	return child
}

func ssgiScopeDisposed(s *core.Scope) bool {
	return s != nil && s.Disposed()
}

// NewSSGIPass creates a scope-owned [SSGIPass] on dev.
func NewSSGIPass(cx *core.Scope, dev *gpu.Device, opts SSGIOptions) (*SSGIPass, error) {
	if err := opts.Validate(); err != nil {
		return nil, err
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if ssgiScopeDisposed(cx) {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidSSGI)
	}
	traceMod, tempMod, denoiseMod, compMod, err := getSSGIShaders()
	if err != nil {
		return nil, err
	}

	opts = opts.normalized()
	align := uint64(dev.Limits().MinUniformBufferAlignment)
	if align < 256 {
		align = 256
	}
	stride := ((ssgiMaxUniformSize + align - 1) / align) * align

	baseScope := ssgiChildScope(cx)
	p := &SSGIPass{
		cx:           cx,
		baseScope:    baseScope,
		dev:          dev,
		opts:         opts,
		compMod:      compMod,
		ringStride:   stride,
		traceLabel:   opts.Label + ".trace",
		tempLabel:    opts.Label + ".temporal",
		denoiseLabel: opts.Label + ".denoise",
		compLabel:    opts.Label + ".composite",
	}

	var initErr error
	ssgiRunInScope(baseScope, func() {
		if p.linearSamp, initErr = dev.CreateSampler(baseScope, gpu.SamplerDesc{
			Label:     opts.Label + ".linear",
			MinFilter: gpu.FilterLinear,
			MagFilter: gpu.FilterLinear,
			AddressU:  gpu.AddressClampToEdge,
			AddressV:  gpu.AddressClampToEdge,
			Retained:  opts.Retained,
		}); initErr != nil {
			return
		}
		if p.nearestSamp, initErr = dev.CreateSampler(baseScope, gpu.SamplerDesc{
			Label:     opts.Label + ".nearest",
			MinFilter: gpu.FilterNearest,
			MagFilter: gpu.FilterNearest,
			AddressU:  gpu.AddressClampToEdge,
			AddressV:  gpu.AddressClampToEdge,
			Retained:  opts.Retained,
		}); initErr != nil {
			return
		}

		makeFallback := func(name string, px [4]byte) (*gpu.Texture, error) {
			tex, err := dev.CreateTexture(baseScope, gpu.TextureDesc{
				Label:     opts.Label + "." + name,
				Width:     1,
				Height:    1,
				MipLevels: 1,
				Format:    gpu.FormatRGBA8Unorm,
				Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
				Retained:  opts.Retained,
			})
			if err != nil {
				return nil, err
			}
			dev.WriteTextureMip(tex, 0, 0, px[:], 4)
			p.baseTracked.add(baseScope, GPUResource{
				Label:  opts.Label + "." + name,
				Kind:   GPUResourceTexture,
				Bytes:  gpu.FormatRGBA8Unorm.ByteSize(1, 1),
				Format: gpu.FormatRGBA8Unorm.String(),
				Owner:  ssgiResourceOwner,
			})
			return tex, nil
		}

		if p.fallbackNormal, initErr = makeFallback("fallback_normal", [4]byte{128, 128, 255, 255}); initErr != nil {
			return
		}
		if p.fallbackVelocity, initErr = makeFallback("fallback_velocity", [4]byte{0, 0, 0, 0}); initErr != nil {
			return
		}
		if p.fallbackWhite, initErr = makeFallback("fallback_white", [4]byte{255, 255, 255, 255}); initErr != nil {
			return
		}
		if p.fallbackBlack, initErr = makeFallback("fallback_black", [4]byte{0, 0, 0, 0}); initErr != nil {
			return
		}

		if p.uniLayout, initErr = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label: opts.Label + ".uni_layout",
			Entries: []gpu.BindGroupLayoutEntry{{
				Binding:          0,
				Visibility:       gpu.StageFragment,
				Type:             gpu.BindingUniform,
				HasDynamicOffset: true,
			}},
		}); initErr != nil {
			return
		}

		if p.traceLayout, initErr = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label: opts.Label + ".trace_layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
		}); initErr != nil {
			return
		}

		if p.temporalLayout, initErr = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label: opts.Label + ".temporal_layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 5, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 6, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				{Binding: 7, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
		}); initErr != nil {
			return
		}

		if p.denoiseLayout, initErr = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label: opts.Label + ".denoise_layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
		}); initErr != nil {
			return
		}

		if p.compLayout, initErr = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label: opts.Label + ".comp_layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
		}); initErr != nil {
			return
		}

		if p.tracePipe, initErr = dev.CreatePipeline(baseScope, gpu.PipelineDesc{
			Label:    opts.Label + ".trace_pipe",
			Vertex:   gpu.ShaderStage{Module: traceMod, EntryPoint: "vs_ssgi_fs"},
			Fragment: gpu.ShaderStage{Module: traceMod, EntryPoint: "fs_ssgi_trace"},
			Layouts:  []*gpu.BindGroupLayout{p.uniLayout, p.traceLayout},
			Primitive: gpu.PrimitiveState{
				Topology:  gpu.TopologyTriangleList,
				FrontFace: gpu.FrontCCW,
				CullMode:  gpu.CullNone,
			},
			Targets: []gpu.ColorTargetState{
				{Format: opts.OutputFormat, WriteMask: gpu.ColorWriteAll},
				{Format: gpu.FormatRGBA16Float, WriteMask: gpu.ColorWriteAll},
			},
			Retained: opts.Retained,
		}); initErr != nil {
			return
		}
		p.baseTracked.addPipeline(baseScope, opts.Label+".trace_pipe", ssgiResourceOwner)

		if p.temporalPipe, initErr = dev.CreatePipeline(baseScope, gpu.PipelineDesc{
			Label:    opts.Label + ".temporal_pipe",
			Vertex:   gpu.ShaderStage{Module: tempMod, EntryPoint: "vs_ssgi_fs"},
			Fragment: gpu.ShaderStage{Module: tempMod, EntryPoint: "fs_ssgi_temporal"},
			Layouts:  []*gpu.BindGroupLayout{p.uniLayout, p.temporalLayout},
			Primitive: gpu.PrimitiveState{
				Topology:  gpu.TopologyTriangleList,
				FrontFace: gpu.FrontCCW,
				CullMode:  gpu.CullNone,
			},
			Targets:  []gpu.ColorTargetState{{Format: opts.OutputFormat, WriteMask: gpu.ColorWriteAll}},
			Retained: opts.Retained,
		}); initErr != nil {
			return
		}
		p.baseTracked.addPipeline(baseScope, opts.Label+".temporal_pipe", ssgiResourceOwner)

		if p.denoisePipe, initErr = dev.CreatePipeline(baseScope, gpu.PipelineDesc{
			Label:    opts.Label + ".denoise_pipe",
			Vertex:   gpu.ShaderStage{Module: denoiseMod, EntryPoint: "vs_ssgi_fs"},
			Fragment: gpu.ShaderStage{Module: denoiseMod, EntryPoint: "fs_ssgi_denoise"},
			Layouts:  []*gpu.BindGroupLayout{p.uniLayout, p.denoiseLayout},
			Primitive: gpu.PrimitiveState{
				Topology:  gpu.TopologyTriangleList,
				FrontFace: gpu.FrontCCW,
				CullMode:  gpu.CullNone,
			},
			Targets:  []gpu.ColorTargetState{{Format: opts.OutputFormat, WriteMask: gpu.ColorWriteAll}},
			Retained: opts.Retained,
		}); initErr != nil {
			return
		}
		p.baseTracked.addPipeline(baseScope, opts.Label+".denoise_pipe", ssgiResourceOwner)
	})
	if initErr != nil {
		_ = p.Close()
		return nil, initErr
	}

	if err := p.allocateRing(ssgiInitialRingCap); err != nil {
		_ = p.Close()
		return nil, err
	}
	tw, th := ssgiTraceSizeFor(opts.Width, opts.Height, opts.HalfResolution)
	if err := p.allocateTargets(tw, th); err != nil {
		_ = p.Close()
		return nil, err
	}
	return p, nil
}

func (p *SSGIPass) allocateRing(capacity int) error {
	size := uint64(capacity) * p.ringStride
	ringScope := ssgiChildScope(p.baseScope)
	var buf *gpu.Buffer
	var grp *gpu.BindGroup
	var trackID uint64
	var err error
	ssgiRunInScope(ringScope, func() {
		buf, err = p.dev.CreateBuffer(ringScope, gpu.BufferDesc{
			Label:    p.opts.Label + ".uniform_ring",
			Size:     size,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: p.opts.Retained,
		})
		if err != nil {
			return
		}
		grp, err = p.dev.CreateBindGroupDesc(ringScope, gpu.BindGroupDesc{
			Label:  p.opts.Label + ".uniform_ring.bg",
			Layout: p.uniLayout,
			Entries: []gpu.BindGroupEntry{{
				Binding: 0,
				Buffer:  buf,
				Offset:  0,
				Size:    ssgiMaxUniformSize,
			}},
		})
		if err != nil {
			_ = buf.Close()
			buf = nil
			return
		}
		trackID = trackGPUResource(ringScope, GPUResource{
			Label: p.opts.Label + ".uniform_ring",
			Kind:  GPUResourceBuffer,
			Bytes: size,
			Owner: ssgiResourceOwner,
		})
	})
	if err != nil {
		disposeScope(ringScope)
		return err
	}
	if p.ringBuf != nil {
		p.retiredRings = append(p.retiredRings, ssgiRetiredRing{
			scope:   p.ringScope,
			buf:     p.ringBuf,
			group:   p.ringGroup,
			trackID: p.ringTrackID,
		})
	}
	p.ringScope = ringScope
	p.ringBuf = buf
	p.ringGroup = grp
	p.ringTrackID = trackID
	p.ringCap = capacity
	p.ringCursor = 0
	p.ringEpoch = p.dev.Epoch()
	p.ringShadow = make([]byte, size)
	p.ringUploaded = make([]bool, capacity)
	return nil
}

// ensureRingSlots guarantees that `needed` contiguous dynamic uniform slots are available
// in the active uniform buffer, growing and retiring the old buffer only when exceeded in-frame.
func (p *SSGIPass) ensureRingSlots(needed int) (int, error) {
	if p.ringBuf == nil || p.ringCursor+needed > p.ringCap {
		nextCap := max(p.ringCap*2, ssgiInitialRingCap)
		for nextCap < needed {
			nextCap *= 2
		}
		if err := p.allocateRing(nextCap); err != nil {
			return 0, err
		}
	}
	if epoch := p.dev.Epoch(); epoch != p.ringEpoch {
		clear(p.ringUploaded)
		p.ringEpoch = epoch
	}
	base := p.ringCursor
	p.ringCursor += needed
	return base, nil
}

// stageUniformSlot copies data into slot in the CPU shadow buffer and reports whether
// its bytes changed relative to the last uploaded content of that slot.
func (p *SSGIPass) stageUniformSlot(slot int, data []byte) bool {
	off := uint64(slot) * p.ringStride
	dst := p.ringShadow[off : off+uint64(len(data))]
	if p.ringUploaded[slot] && bytes.Equal(dst, data) {
		return false
	}
	copy(dst, data)
	p.ringUploaded[slot] = true
	return true
}

func (p *SSGIPass) flushUniformSlots(baseSlot, count int) {
	if count <= 0 {
		return
	}
	start := uint64(baseSlot) * p.ringStride
	end := uint64(baseSlot+count) * p.ringStride
	p.dev.WriteBuffer(p.ringBuf, start, p.ringShadow[start:end])
}

func (p *SSGIPass) allocateTargets(w, h uint32) error {
	tScope := ssgiChildScope(p.baseScope)
	t := &ssgiTargets{
		scope:  tScope,
		width:  w,
		height: h,
	}
	var err error
	ssgiRunInScope(tScope, func() {
		makeTex := func(suffix string, format gpu.TextureFormat) (*gpu.Texture, error) {
			tex, err := p.dev.CreateTexture(tScope, gpu.TextureDesc{
				Label:     p.opts.Label + "." + suffix,
				Width:     w,
				Height:    h,
				MipLevels: 1,
				Format:    format,
				Usage:     gpu.TextureRenderAttachment | gpu.TextureSampled | gpu.TextureCopySrc,
				Retained:  p.opts.Retained,
			})
			if err != nil {
				return nil, err
			}
			t.tracked.add(tScope, GPUResource{
				Label:  p.opts.Label + "." + suffix,
				Kind:   GPUResourceTexture,
				Bytes:  format.ByteSize(w, h),
				Format: format.String(),
				Owner:  ssgiResourceOwner,
			})
			return tex, nil
		}

		if t.rawGI, err = makeTex("raw_gi", p.opts.OutputFormat); err != nil {
			return
		}
		for i := range 2 {
			if t.geo[i], err = makeTex(fmt.Sprintf("geo_%d", i), gpu.FormatRGBA16Float); err != nil {
				return
			}
			if t.history[i], err = makeTex(fmt.Sprintf("history_%d", i), p.opts.OutputFormat); err != nil {
				return
			}
			if t.denoise[i], err = makeTex(fmt.Sprintf("denoise_%d", i), p.opts.OutputFormat); err != nil {
				return
			}
		}

		// Pre-create all internal denoise bind groups for zero steady-state allocations.
		for g := range 2 {
			sources := [3]*gpu.Texture{t.history[g], t.denoise[0], t.denoise[1]}
			for k := range 3 {
				t.denoiseBG[g][k], err = p.dev.CreateBindGroupDesc(tScope, gpu.BindGroupDesc{
					Label:  fmt.Sprintf("%s.denoise_bg_%d_%d", p.opts.Label, g, k),
					Layout: p.denoiseLayout,
					Entries: []gpu.BindGroupEntry{
						{Binding: 0, Texture: sources[k]},
						{Binding: 1, Texture: t.geo[g]},
						{Binding: 2, Sampler: p.nearestSamp},
					},
				})
				if err != nil {
					return
				}
			}
		}
		t.hasTargets = true
	})
	if err != nil {
		t.hasTargets = true
		t.closeAll()
		return err
	}

	if p.targets != nil {
		p.retiredTargets = append(p.retiredTargets, p.targets)
	}
	p.retireExternalCaches()
	p.targets = t
	p.historyValid = false
	p.hasOutput = false
	p.historyAge = 0
	p.historyIdx = 0
	p.hasPrevCamera = false
	p.outputTex = t.history[0]
	return nil
}

func (p *SSGIPass) retireExternalCaches() {
	for i := range p.traceCache {
		p.retiredBGs = append(p.retiredBGs, ssgiRetiredBG{
			scope: p.traceCache[i].scope,
			group: p.traceCache[i].group,
		})
	}
	p.traceCache = p.traceCache[:0]
	for i := range p.temporalCache {
		p.retiredBGs = append(p.retiredBGs, ssgiRetiredBG{
			scope: p.temporalCache[i].scope,
			group: p.temporalCache[i].group,
		})
	}
	p.temporalCache = p.temporalCache[:0]
	for i := range p.compCache {
		p.retiredBGs = append(p.retiredBGs, ssgiRetiredBG{
			scope: p.compCache[i].scope,
			group: p.compCache[i].group,
		})
	}
	p.compCache = p.compCache[:0]
}

// Options returns the active normalized [SSGIOptions].
func (p *SSGIPass) Options() SSGIOptions {
	if p == nil {
		return SSGIOptions{}
	}
	return p.opts
}

// SetOptions validates and applies updated [SSGIOptions]. Changing Width, Height, or
// HalfResolution resets temporal history and reallocates internal render targets when
// the trace dimensions change (committing p.opts only after allocation succeeds).
// Changing OutputFormat is not supported in place.
func (p *SSGIPass) SetOptions(opts SSGIOptions) error {
	if p == nil || p.closed || ssgiScopeDisposed(p.baseScope) {
		return fmt.Errorf("%w: ssgi pass is not valid", ErrInvalidSSGI)
	}
	if p.dev == nil || p.dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: device is lost"}
	}
	if !p.Valid() {
		return fmt.Errorf("%w: ssgi pass is not valid", ErrInvalidSSGI)
	}
	if err := opts.Validate(); err != nil {
		return err
	}
	norm := opts.normalized()
	if norm.OutputFormat != p.opts.OutputFormat {
		return fmt.Errorf("%w: SetOptions cannot change OutputFormat (%s -> %s); create a new SSGIPass", ErrInvalidSSGI, p.opts.OutputFormat, norm.OutputFormat)
	}
	prevW, prevH := ssgiTraceSizeFor(p.opts.Width, p.opts.Height, p.opts.HalfResolution)
	nextW, nextH := ssgiTraceSizeFor(norm.Width, norm.Height, norm.HalfResolution)
	resChanged := norm.Width != p.opts.Width || norm.Height != p.opts.Height || norm.HalfResolution != p.opts.HalfResolution
	if prevW != nextW || prevH != nextH {
		if err := p.allocateTargets(nextW, nextH); err != nil {
			return err
		}
	} else if resChanged {
		p.ResetHistory()
	}
	p.opts = norm
	return nil
}

// Width returns the full-resolution input viewport width in pixels.
func (p *SSGIPass) Width() uint32 {
	if p == nil {
		return 0
	}
	return p.opts.Width
}

// Height returns the full-resolution input viewport height in pixels.
func (p *SSGIPass) Height() uint32 {
	if p == nil {
		return 0
	}
	return p.opts.Height
}

// TraceWidth returns the internal SSGI trace/output texture width in pixels.
func (p *SSGIPass) TraceWidth() uint32 {
	if p == nil || p.targets == nil {
		return 0
	}
	return p.targets.width
}

// TraceHeight returns the internal SSGI trace/output texture height in pixels.
func (p *SSGIPass) TraceHeight() uint32 {
	if p == nil || p.targets == nil {
		return 0
	}
	return p.targets.height
}

// FrameCount returns the number of [SSGIPass.Execute] frames rendered since creation.
func (p *SSGIPass) FrameCount() uint64 {
	if p == nil {
		return 0
	}
	return p.frameCount
}

// Output returns the latest indirect GI irradiance texture produced by [SSGIPass.Execute],
// or nil if the pass is nil, closed, lost, or disposed.
func (p *SSGIPass) Output() *gpu.Texture {
	if !p.Valid() || p.outputTex == nil || !p.outputTex.Valid() {
		return nil
	}
	return p.outputTex
}

// Valid reports whether p's GPU resources are open on a live device and its owning scope is live.
func (p *SSGIPass) Valid() bool {
	return p != nil && !p.closed &&
		!ssgiScopeDisposed(p.baseScope) &&
		p.dev != nil && !p.dev.IsLost() &&
		p.linearSamp.Valid() && p.nearestSamp.Valid() &&
		p.tracePipe.Valid() && p.temporalPipe.Valid() && p.denoisePipe.Valid() &&
		p.ringBuf.Valid() && p.ringGroup.Valid() &&
		p.targets != nil && p.targets.hasTargets && p.targets.rawGI.Valid()
}

// ResetHistory clears temporal accumulation history so the next [SSGIPass.Execute] starts
// fresh without reprojecting stale frames (for example after camera teleports or scene swaps).
func (p *SSGIPass) ResetHistory() {
	if p == nil {
		return
	}
	p.historyValid = false
	p.historyAge = 0
	p.hasPrevCamera = false
}

// BeginFrame resets the per-frame dynamic uniform ring cursor and safely releases GPU
// resources retired during previous frames (resize targets, grown uniform rings, evicted
// bind groups). Call once per frame after the previous frame's encoder has been submitted.
func (p *SSGIPass) BeginFrame() {
	if p == nil || p.closed {
		return
	}
	p.ringCursor = 0
	p.flushRetired()
}

func (p *SSGIPass) flushRetired() {
	for i := range p.retiredBGs {
		if p.retiredBGs[i].group != nil {
			_ = p.retiredBGs[i].group.Close()
		}
		disposeScope(p.retiredBGs[i].scope)
	}
	p.retiredBGs = p.retiredBGs[:0]

	for i := range p.retiredRings {
		r := p.retiredRings[i]
		if r.group != nil {
			_ = r.group.Close()
		}
		if r.buf != nil {
			_ = r.buf.Close()
		}
		untrackGPUResource(r.trackID)
		disposeScope(r.scope)
	}
	p.retiredRings = p.retiredRings[:0]

	for i := range p.retiredTargets {
		p.retiredTargets[i].closeAll()
		p.retiredTargets[i] = nil
	}
	p.retiredTargets = p.retiredTargets[:0]
}

// Resize updates the full-resolution pass dimensions, retiring old offscreen targets safely
// (without closing them mid-encoder) and resetting temporal history so no stale pixels leak
// across the resize boundary. Dimensions are committed only if target reallocation succeeds.
func (p *SSGIPass) Resize(width, height uint32) error {
	if p == nil || p.closed || ssgiScopeDisposed(p.baseScope) {
		return fmt.Errorf("%w: ssgi pass is not valid", ErrInvalidSSGI)
	}
	if p.dev == nil || p.dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: device is lost"}
	}
	if !p.Valid() {
		return fmt.Errorf("%w: ssgi pass is not valid", ErrInvalidSSGI)
	}
	if width == 0 || height == 0 {
		return fmt.Errorf("%w: resize dimensions %dx%d must be positive", ErrInvalidSSGI, width, height)
	}
	if p.opts.Width == width && p.opts.Height == height && p.targets != nil && p.targets.hasTargets {
		return nil
	}
	tw, th := ssgiTraceSizeFor(width, height, p.opts.HalfResolution)
	if err := p.allocateTargets(tw, th); err != nil {
		return err
	}
	p.opts.Width = width
	p.opts.Height = height
	return nil
}

func (p *SSGIPass) getTraceBG(scene, depth, normal *gpu.Texture) (*gpu.BindGroup, error) {
	epoch := p.dev.Epoch()
	hit := -1
	w := 0
	for i := range p.traceCache {
		e := p.traceCache[i]
		if e.epoch != epoch || !e.group.Valid() || !e.scene.Valid() || !e.depth.Valid() || !e.normal.Valid() {
			p.retiredBGs = append(p.retiredBGs, ssgiRetiredBG{scope: e.scope, group: e.group})
			continue
		}
		p.traceCache[w] = e
		if e.scene == scene && e.depth == depth && e.normal == normal {
			hit = w
		}
		w++
	}
	p.traceCache = p.traceCache[:w]
	if hit >= 0 {
		e := p.traceCache[hit]
		if hit != len(p.traceCache)-1 {
			copy(p.traceCache[hit:], p.traceCache[hit+1:])
			p.traceCache[len(p.traceCache)-1] = e
		}
		return e.group, nil
	}

	bgScope := ssgiChildScope(p.baseScope)
	var bg *gpu.BindGroup
	var err error
	ssgiRunInScope(bgScope, func() {
		bg, err = p.dev.CreateBindGroupDesc(bgScope, gpu.BindGroupDesc{
			Label:  p.opts.Label + ".trace_bg",
			Layout: p.traceLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Texture: scene},
				{Binding: 1, Texture: depth},
				{Binding: 2, Texture: normal},
				{Binding: 3, Sampler: p.linearSamp},
				{Binding: 4, Sampler: p.nearestSamp},
			},
		})
	})
	if err != nil {
		disposeScope(bgScope)
		return nil, err
	}
	if len(p.traceCache) >= ssgiMaxBGCache {
		evicted := p.traceCache[0]
		copy(p.traceCache, p.traceCache[1:])
		p.traceCache = p.traceCache[:len(p.traceCache)-1]
		p.retiredBGs = append(p.retiredBGs, ssgiRetiredBG{scope: evicted.scope, group: evicted.group})
	}
	p.traceCache = append(p.traceCache, ssgiTraceBGEntry{
		scene:  scene,
		depth:  depth,
		normal: normal,
		epoch:  epoch,
		scope:  bgScope,
		group:  bg,
	})
	return bg, nil
}

func (p *SSGIPass) getTemporalBG(writeIdx int, depth, velocity *gpu.Texture) (*gpu.BindGroup, error) {
	epoch := p.dev.Epoch()
	hit := -1
	w := 0
	for i := range p.temporalCache {
		e := p.temporalCache[i]
		if e.epoch != epoch || !e.group.Valid() || !e.depth.Valid() || !e.velocity.Valid() {
			p.retiredBGs = append(p.retiredBGs, ssgiRetiredBG{scope: e.scope, group: e.group})
			continue
		}
		p.temporalCache[w] = e
		if e.histIdx == writeIdx && e.depth == depth && e.velocity == velocity {
			hit = w
		}
		w++
	}
	p.temporalCache = p.temporalCache[:w]
	if hit >= 0 {
		e := p.temporalCache[hit]
		if hit != len(p.temporalCache)-1 {
			copy(p.temporalCache[hit:], p.temporalCache[hit+1:])
			p.temporalCache[len(p.temporalCache)-1] = e
		}
		return e.group, nil
	}

	readIdx := 1 - writeIdx
	bgScope := ssgiChildScope(p.baseScope)
	var bg *gpu.BindGroup
	var err error
	ssgiRunInScope(bgScope, func() {
		bg, err = p.dev.CreateBindGroupDesc(bgScope, gpu.BindGroupDesc{
			Label:  p.opts.Label + ".temporal_bg",
			Layout: p.temporalLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Texture: p.targets.rawGI},
				{Binding: 1, Texture: p.targets.history[readIdx]},
				{Binding: 2, Texture: p.targets.geo[writeIdx]},
				{Binding: 3, Texture: p.targets.geo[readIdx]},
				{Binding: 4, Texture: depth},
				{Binding: 5, Texture: velocity},
				{Binding: 6, Sampler: p.linearSamp},
				{Binding: 7, Sampler: p.nearestSamp},
			},
		})
	})
	if err != nil {
		disposeScope(bgScope)
		return nil, err
	}
	if len(p.temporalCache) >= ssgiMaxBGCache {
		evicted := p.temporalCache[0]
		copy(p.temporalCache, p.temporalCache[1:])
		p.temporalCache = p.temporalCache[:len(p.temporalCache)-1]
		p.retiredBGs = append(p.retiredBGs, ssgiRetiredBG{scope: evicted.scope, group: evicted.group})
	}
	p.temporalCache = append(p.temporalCache, ssgiTemporalBGEntry{
		histIdx:  writeIdx,
		depth:    depth,
		velocity: velocity,
		epoch:    epoch,
		scope:    bgScope,
		group:    bg,
	})
	return bg, nil
}

func (p *SSGIPass) getCompositePipeline(format gpu.TextureFormat) (*gpu.Pipeline, error) {
	for i := range p.compPipes {
		if p.compPipes[i].format == format && p.compPipes[i].pipe.Valid() {
			return p.compPipes[i].pipe, nil
		}
	}
	var pipe *gpu.Pipeline
	var err error
	label := p.opts.Label + ".comp_pipe." + format.String()
	ssgiRunInScope(p.baseScope, func() {
		pipe, err = p.dev.CreatePipeline(p.baseScope, gpu.PipelineDesc{
			Label:    label,
			Vertex:   gpu.ShaderStage{Module: p.compMod, EntryPoint: "vs_ssgi_fs"},
			Fragment: gpu.ShaderStage{Module: p.compMod, EntryPoint: "fs_ssgi_composite"},
			Layouts:  []*gpu.BindGroupLayout{p.uniLayout, p.compLayout},
			Primitive: gpu.PrimitiveState{
				Topology:  gpu.TopologyTriangleList,
				FrontFace: gpu.FrontCCW,
				CullMode:  gpu.CullNone,
			},
			Targets:  []gpu.ColorTargetState{{Format: format, WriteMask: gpu.ColorWriteAll}},
			Retained: p.opts.Retained,
		})
		if err == nil {
			p.baseTracked.addPipeline(p.baseScope, label, ssgiResourceOwner)
		}
	})
	if err != nil {
		return nil, err
	}
	p.compPipes = append(p.compPipes, ssgiCompPipeEntry{format: format, pipe: pipe})
	return pipe, nil
}

func (p *SSGIPass) getCompositeBG(scene, gi, albedo *gpu.Texture) (*gpu.BindGroup, error) {
	epoch := p.dev.Epoch()
	hit := -1
	w := 0
	for i := range p.compCache {
		e := p.compCache[i]
		if e.epoch != epoch || !e.group.Valid() || !e.scene.Valid() || !e.gi.Valid() || !e.albedo.Valid() {
			p.retiredBGs = append(p.retiredBGs, ssgiRetiredBG{scope: e.scope, group: e.group})
			continue
		}
		p.compCache[w] = e
		if e.scene == scene && e.gi == gi && e.albedo == albedo {
			hit = w
		}
		w++
	}
	p.compCache = p.compCache[:w]
	if hit >= 0 {
		e := p.compCache[hit]
		if hit != len(p.compCache)-1 {
			copy(p.compCache[hit:], p.compCache[hit+1:])
			p.compCache[len(p.compCache)-1] = e
		}
		return e.group, nil
	}

	bgScope := ssgiChildScope(p.baseScope)
	var bg *gpu.BindGroup
	var err error
	ssgiRunInScope(bgScope, func() {
		bg, err = p.dev.CreateBindGroupDesc(bgScope, gpu.BindGroupDesc{
			Label:  p.opts.Label + ".comp_bg",
			Layout: p.compLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Texture: scene},
				{Binding: 1, Texture: gi},
				{Binding: 2, Texture: albedo},
				{Binding: 3, Sampler: p.linearSamp},
			},
		})
	})
	if err != nil {
		disposeScope(bgScope)
		return nil, err
	}
	if len(p.compCache) >= ssgiMaxBGCache {
		evicted := p.compCache[0]
		copy(p.compCache, p.compCache[1:])
		p.compCache = p.compCache[:len(p.compCache)-1]
		p.retiredBGs = append(p.retiredBGs, ssgiRetiredBG{scope: evicted.scope, group: evicted.group})
	}
	p.compCache = append(p.compCache, ssgiCompBGEntry{
		scene:  scene,
		gi:     gi,
		albedo: albedo,
		epoch:  epoch,
		scope:  bgScope,
		group:  bg,
	})
	return bg, nil
}

func ssgiMat4Finite(m math3d.Mat4) bool {
	for _, f := range m {
		if !finite(f) {
			return false
		}
	}
	return true
}

func ssgiPutFloat32(dst []byte, off int, v float32) {
	binary.LittleEndian.PutUint32(dst[off:], math.Float32bits(v))
}

func ssgiPutMat4(dst []byte, off int, m math3d.Mat4) {
	for i, f := range m {
		binary.LittleEndian.PutUint32(dst[off+i*4:], math.Float32bits(f))
	}
}

func (p *SSGIPass) resolveCamera(in SSGIInput) (view, invView, proj, invProj math3d.Mat4, revZ bool, err error) {
	view = in.ViewMatrix
	if view == (math3d.Mat4{}) {
		view = math3d.Mat4Identity()
	} else if !ssgiMat4Finite(view) {
		return math3d.Mat4{}, math3d.Mat4{}, math3d.Mat4{}, math3d.Mat4{}, false, fmt.Errorf("%w: ViewMatrix contains non-finite value", ErrInvalidSSGI)
	}
	var ok bool
	if invView, ok = view.Inverse(); !ok || !ssgiMat4Finite(invView) {
		return math3d.Mat4{}, math3d.Mat4{}, math3d.Mat4{}, math3d.Mat4{}, false, fmt.Errorf("%w: ViewMatrix is singular", ErrInvalidSSGI)
	}

	proj = in.ProjMatrix
	if proj == (math3d.Mat4{}) {
		aspect := float32(p.opts.Width) / float32(max(p.opts.Height, 1))
		if p.opts.ReversedZ {
			proj = math3d.PerspectiveReversedZO(math3d.DegToRad(60), aspect, 0.1, 100.0)
		} else {
			proj = math3d.Perspective(math3d.DegToRad(60), aspect, 0.1, 100.0)
		}
	} else if !ssgiMat4Finite(proj) {
		return math3d.Mat4{}, math3d.Mat4{}, math3d.Mat4{}, math3d.Mat4{}, false, fmt.Errorf("%w: ProjMatrix contains non-finite value", ErrInvalidSSGI)
	}

	if in.InvProjMatrix != (math3d.Mat4{}) {
		if !ssgiMat4Finite(in.InvProjMatrix) {
			return math3d.Mat4{}, math3d.Mat4{}, math3d.Mat4{}, math3d.Mat4{}, false, fmt.Errorf("%w: InvProjMatrix contains non-finite value", ErrInvalidSSGI)
		}
		invProj = in.InvProjMatrix
	} else {
		if invProj, ok = proj.Inverse(); !ok || !ssgiMat4Finite(invProj) {
			return math3d.Mat4{}, math3d.Mat4{}, math3d.Mat4{}, math3d.Mat4{}, false, fmt.Errorf("%w: ProjMatrix is singular", ErrInvalidSSGI)
		}
	}

	_, _, _, detectedRevZ := postClipPlanes(proj)
	revZ = p.opts.ReversedZ || detectedRevZ
	return view, invView, proj, invProj, revZ, nil
}

// Render is an alias for [SSGIPass.Execute].
func (p *SSGIPass) Render(enc RenderPassRecorder, input SSGIInput) error {
	return p.Execute(enc, input)
}

// Execute records the SSGI hemisphere ray-march, spatiotemporal reprojection/accumulation,
// and edge-preserving à-trous spatial denoise passes onto enc without calling dev.Submit.
// After submission, [SSGIPass.Output] holds the indirect bounce irradiance texture.
func (p *SSGIPass) Execute(enc RenderPassRecorder, input SSGIInput) error {
	if p == nil || p.closed || ssgiScopeDisposed(p.baseScope) {
		return fmt.Errorf("%w: ssgi pass is not valid", ErrInvalidSSGI)
	}
	if p.dev == nil || p.dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: device is lost"}
	}
	if !p.Valid() {
		return fmt.Errorf("%w: ssgi pass GPU resources are not valid", ErrInvalidSSGI)
	}
	if enc == nil {
		return fmt.Errorf("%w: nil render pass recorder", ErrInvalidSSGI)
	}
	if input.SceneColor == nil || !input.SceneColor.Valid() {
		return fmt.Errorf("%w: invalid SceneColor texture", ErrInvalidSSGI)
	}
	if input.Depth == nil || !input.Depth.Valid() {
		return fmt.Errorf("%w: invalid Depth texture", ErrInvalidSSGI)
	}
	if d := input.SceneColor.Desc(); d.Width != p.opts.Width || d.Height != p.opts.Height {
		return fmt.Errorf("%w: SceneColor is %dx%d, pass is %dx%d", ErrInvalidSSGI, d.Width, d.Height, p.opts.Width, p.opts.Height)
	}
	if d := input.Depth.Desc(); d.Width != p.opts.Width || d.Height != p.opts.Height {
		return fmt.Errorf("%w: Depth is %dx%d, pass is %dx%d", ErrInvalidSSGI, d.Width, d.Height, p.opts.Width, p.opts.Height)
	}
	if input.Normal != nil {
		if !input.Normal.Valid() {
			return fmt.Errorf("%w: invalid Normal texture", ErrInvalidSSGI)
		}
		if d := input.Normal.Desc(); d.Width != p.opts.Width || d.Height != p.opts.Height {
			return fmt.Errorf("%w: Normal is %dx%d, pass is %dx%d", ErrInvalidSSGI, d.Width, d.Height, p.opts.Width, p.opts.Height)
		}
	}
	if input.Velocity != nil {
		if !input.Velocity.Valid() {
			return fmt.Errorf("%w: invalid Velocity texture", ErrInvalidSSGI)
		}
		if d := input.Velocity.Desc(); d.Width != p.opts.Width || d.Height != p.opts.Height {
			return fmt.Errorf("%w: Velocity is %dx%d, pass is %dx%d", ErrInvalidSSGI, d.Width, d.Height, p.opts.Width, p.opts.Height)
		}
	}

	view, invView, proj, invProj, revZ, err := p.resolveCamera(input)
	if err != nil {
		return err
	}
	curViewProj := proj.Mul(view)

	if input.ResetHistory {
		p.historyValid = false
		p.historyAge = 0
		p.hasPrevCamera = false
	}

	prevVP := input.PrevViewProj
	if prevVP != (math3d.Mat4{}) && !ssgiMat4Finite(prevVP) {
		return fmt.Errorf("%w: PrevViewProj contains non-finite value", ErrInvalidSSGI)
	}
	if prevVP == (math3d.Mat4{}) {
		if p.hasPrevCamera {
			prevVP = p.prevViewProj
		} else {
			prevVP = curViewProj
		}
	}
	prevView := input.PrevViewMatrix
	if prevView != (math3d.Mat4{}) && !ssgiMat4Finite(prevView) {
		return fmt.Errorf("%w: PrevViewMatrix contains non-finite value", ErrInvalidSSGI)
	}
	if prevView == (math3d.Mat4{}) {
		if p.hasPrevCamera {
			prevView = p.prevView
		} else {
			prevView = view
		}
	}

	writeIdx := 1 - p.historyIdx
	if !p.historyValid {
		writeIdx = 0
	}

	bindNormal := p.fallbackNormal
	var hasNormal float32
	if input.Normal != nil {
		bindNormal = input.Normal
		hasNormal = 1.0
	}
	bindVel := p.fallbackVelocity
	var hasVel float32
	if input.Velocity != nil {
		bindVel = input.Velocity
		hasVel = 1.0
	}

	traceBG, err := p.getTraceBG(input.SceneColor, input.Depth, bindNormal)
	if err != nil {
		return err
	}
	tempBG, err := p.getTemporalBG(writeIdx, input.Depth, bindVel)
	if err != nil {
		return err
	}

	// Reserve all contiguous dynamic uniform slots for trace + temporal + denoise passes
	// and upload them in one single WriteBuffer call.
	totalSlots := 2 + p.opts.DenoisePasses
	baseSlot, err := p.ensureRingSlots(totalSlots)
	if err != nil {
		return err
	}

	var normalIsWorld float32
	if p.opts.NormalSpace == SSGINormalWorld {
		normalIsWorld = 1.0
	}
	var revZFlag float32
	if revZ {
		revZFlag = 1.0
	}
	var uvSnapX, uvSnapY, halfSnapFlag float32
	if p.opts.HalfResolution && p.opts.Width > p.targets.width && p.opts.Height > p.targets.height {
		// Align half-resolution pixel centers onto exact full-resolution texel centers
		// rather than ambiguous borders between adjacent full-resolution texels.
		uvSnapX = -0.5 / float32(p.opts.Width)
		uvSnapY = -0.5 / float32(p.opts.Height)
		halfSnapFlag = 1.0
	}
	frameJitter := float32(math.Mod(float64(p.frameCount)*ssgiGoldenRatioStep, 1.0))

	// Stage slot 0: trace uniform.
	buf := p.uniScratch[:ssgiTraceUniformSize]
	ssgiPutMat4(buf, 0, proj)
	ssgiPutMat4(buf, 64, invProj)
	ssgiPutMat4(buf, 128, view)
	ssgiPutMat4(buf, 192, invView)
	ssgiPutFloat32(buf, 256, float32(p.opts.RayCount))
	ssgiPutFloat32(buf, 260, float32(p.opts.MaxSteps))
	ssgiPutFloat32(buf, 264, float32(p.opts.BinarySteps))
	ssgiPutFloat32(buf, 268, p.opts.MaxDistance)
	ssgiPutFloat32(buf, 272, p.opts.Thickness)
	ssgiPutFloat32(buf, 276, p.opts.Intensity)
	ssgiPutFloat32(buf, 280, p.opts.BounceClamp)
	ssgiPutFloat32(buf, 284, frameJitter)
	ssgiPutFloat32(buf, 288, 1.0/float32(p.opts.Width))
	ssgiPutFloat32(buf, 292, 1.0/float32(p.opts.Height))
	ssgiPutFloat32(buf, 296, hasNormal)
	ssgiPutFloat32(buf, 300, normalIsWorld)
	ssgiPutFloat32(buf, 304, revZFlag)
	ssgiPutFloat32(buf, 308, uvSnapX)
	ssgiPutFloat32(buf, 312, uvSnapY)
	ssgiPutFloat32(buf, 316, 0)
	dirty := p.stageUniformSlot(baseSlot, buf)

	// Stage slot 1: temporal uniform.
	var hasHist float32
	effectiveAlpha := float32(1.0)
	if p.historyValid {
		hasHist = 1.0
		ageAlpha := float32(1.0 / float64(p.historyAge+1))
		effectiveAlpha = max(p.opts.TemporalAlpha, ageAlpha)
	}
	maxGIBound := p.opts.BounceClamp * max(p.opts.Intensity, 1.0)

	tbuf := p.uniScratch[:ssgiTemporalUniformSize]
	ssgiPutMat4(tbuf, 0, invProj)
	ssgiPutMat4(tbuf, 64, invView)
	ssgiPutMat4(tbuf, 128, prevView)
	ssgiPutMat4(tbuf, 192, prevVP)
	ssgiPutFloat32(tbuf, 256, effectiveAlpha)
	ssgiPutFloat32(tbuf, 260, hasHist)
	ssgiPutFloat32(tbuf, 264, hasVel)
	ssgiPutFloat32(tbuf, 268, revZFlag)
	ssgiPutFloat32(tbuf, 272, 1.0/float32(p.targets.width))
	ssgiPutFloat32(tbuf, 276, 1.0/float32(p.targets.height))
	ssgiPutFloat32(tbuf, 280, maxGIBound)
	ssgiPutFloat32(tbuf, 284, halfSnapFlag)
	if p.stageUniformSlot(baseSlot+1, tbuf) {
		dirty = true
	}

	// Stage slots 2..2+DenoisePasses-1: denoise uniforms.
	invW := 1.0 / float32(p.targets.width)
	invH := 1.0 / float32(p.targets.height)
	for i := range p.opts.DenoisePasses {
		step := float32(int(1) << uint(i))
		dbuf := p.uniScratch[:ssgiDenoiseUniformSize]
		ssgiPutFloat32(dbuf, 0, step*invW)
		ssgiPutFloat32(dbuf, 4, step*invH)
		ssgiPutFloat32(dbuf, 8, 0.08) // relative depth sigma
		ssgiPutFloat32(dbuf, 12, 0.6) // luma sigma
		ssgiPutFloat32(dbuf, 16, 0)
		ssgiPutFloat32(dbuf, 20, 0)
		ssgiPutFloat32(dbuf, 24, 0)
		ssgiPutFloat32(dbuf, 28, 0)
		if p.stageUniformSlot(baseSlot+2+i, dbuf) {
			dirty = true
		}
	}

	if dirty {
		p.flushUniformSlots(baseSlot, totalSlots)
	}

	// Pass 1: Hemisphere screen-space ray march + current geometry guide.
	p.traceAtt[0] = gpu.ColorAttachment{
		Texture: p.targets.rawGI,
		LoadOp:  gpu.LoadClear,
		StoreOp: gpu.StoreStore,
	}
	p.traceAtt[1] = gpu.ColorAttachment{
		Texture: p.targets.geo[writeIdx],
		LoadOp:  gpu.LoadClear,
		StoreOp: gpu.StoreStore,
	}
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            p.traceLabel,
		ColorAttachments: p.traceAtt[:],
	})
	pass.SetPipeline(p.tracePipe)
	p.dynOff[0] = uint32(uint64(baseSlot) * p.ringStride)
	pass.SetBindGroup(0, p.ringGroup, p.dynOff[:]...)
	pass.SetBindGroup(1, traceBG)
	pass.Draw(3, 0)
	pass.End()

	// Pass 2: Spatiotemporal reprojection & variance-clamped accumulation.
	p.singleAtt[0] = gpu.ColorAttachment{
		Texture: p.targets.history[writeIdx],
		LoadOp:  gpu.LoadClear,
		StoreOp: gpu.StoreStore,
	}
	pass = enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            p.tempLabel,
		ColorAttachments: p.singleAtt[:],
	})
	pass.SetPipeline(p.temporalPipe)
	p.dynOff[0] = uint32(uint64(baseSlot+1) * p.ringStride)
	pass.SetBindGroup(0, p.ringGroup, p.dynOff[:]...)
	pass.SetBindGroup(1, tempBG)
	pass.Draw(3, 0)
	pass.End()

	// Pass 3: Edge-preserving à-trous spatial denoise iterations.
	outTex := p.targets.history[writeIdx]
	if p.opts.DenoisePasses > 0 {
		srcSlot := 0 // 0 = history[writeIdx], 1 = denoise[0], 2 = denoise[1]
		dstIdx := 0
		for i := range p.opts.DenoisePasses {
			dstTex := p.targets.denoise[dstIdx]
			p.singleAtt[0] = gpu.ColorAttachment{
				Texture: dstTex,
				LoadOp:  gpu.LoadClear,
				StoreOp: gpu.StoreStore,
			}
			pass = enc.BeginRenderPass(gpu.RenderPassDesc{
				Label:            p.denoiseLabel,
				ColorAttachments: p.singleAtt[:],
			})
			pass.SetPipeline(p.denoisePipe)
			p.dynOff[0] = uint32(uint64(baseSlot+2+i) * p.ringStride)
			pass.SetBindGroup(0, p.ringGroup, p.dynOff[:]...)
			pass.SetBindGroup(1, p.targets.denoiseBG[writeIdx][srcSlot])
			pass.Draw(3, 0)
			pass.End()

			outTex = dstTex
			srcSlot = 1 + dstIdx
			dstIdx = 1 - dstIdx
		}
	}

	p.historyIdx = writeIdx
	p.historyValid = true
	p.hasOutput = true
	p.historyAge++
	p.frameCount++
	p.outputTex = outTex
	p.prevView = view
	p.prevViewProj = curViewProj
	p.hasPrevCamera = true
	return nil
}

// Composite adds the latest SSGI bounce texture ([SSGIPass.Output]) onto sceneColor and
// writes the result into dst (or the swapchain when dst is nil). When albedoOrNil is non-nil,
// the indirect GI irradiance is modulated by albedoOrNil.rgb before addition. If called before
// the first [SSGIPass.Execute] (or right after [SSGIPass.Resize]), a zero GI fallback is bound
// so sceneColor passes through cleanly without sampling uninitialized history.
func (p *SSGIPass) Composite(enc RenderPassRecorder, sceneColor, albedoOrNil, dst *gpu.Texture) error {
	return p.CompositeWithScale(enc, sceneColor, albedoOrNil, dst, 1.0)
}

// CompositeWithScale works like [SSGIPass.Composite] with an explicit scale multiplier (>= 0)
// applied to the indirect bounce term.
func (p *SSGIPass) CompositeWithScale(enc RenderPassRecorder, sceneColor, albedoOrNil, dst *gpu.Texture, scale float32) error {
	if p == nil || p.closed || ssgiScopeDisposed(p.baseScope) {
		return fmt.Errorf("%w: ssgi pass is not valid", ErrInvalidSSGI)
	}
	if p.dev == nil || p.dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: device is lost"}
	}
	if !p.Valid() || p.outputTex == nil || !p.outputTex.Valid() {
		return fmt.Errorf("%w: ssgi pass has no valid output texture", ErrInvalidSSGI)
	}
	if enc == nil {
		return fmt.Errorf("%w: nil render pass recorder", ErrInvalidSSGI)
	}
	if !finite(scale) || scale < 0 {
		return fmt.Errorf("%w: composite scale %v must be finite and >= 0", ErrInvalidSSGI, scale)
	}
	if sceneColor == nil || !sceneColor.Valid() {
		return fmt.Errorf("%w: invalid sceneColor texture", ErrInvalidSSGI)
	}
	if albedoOrNil != nil && !albedoOrNil.Valid() {
		return fmt.Errorf("%w: invalid albedo texture", ErrInvalidSSGI)
	}

	giTex := p.outputTex
	if !p.hasOutput {
		giTex = p.fallbackBlack
	}
	if dst != nil {
		if !dst.Valid() {
			return fmt.Errorf("%w: invalid destination texture", ErrInvalidSSGI)
		}
		if dst == sceneColor || dst == albedoOrNil || dst == giTex || dst == p.outputTex {
			return fmt.Errorf("%w: destination texture is also an input", ErrInvalidSSGI)
		}
	}

	var dstFmt gpu.TextureFormat
	if dst != nil {
		dstFmt = dst.Desc().Format
		if dstFmt.IsDepthStencil() || dstFmt.IsCompressed() {
			return fmt.Errorf("%w: unsupported composite destination format %s", ErrInvalidSSGI, dstFmt)
		}
	} else {
		dstFmt = p.dev.SurfaceFormat()
		if dstFmt == gpu.FormatUndefined {
			dstFmt = gpu.FormatRGBA8Unorm
		}
	}

	pipe, err := p.getCompositePipeline(dstFmt)
	if err != nil {
		return err
	}

	bindAlbedo := p.fallbackWhite
	var hasAlbedo float32
	if albedoOrNil != nil {
		bindAlbedo = albedoOrNil
		hasAlbedo = 1.0
	}

	bg, err := p.getCompositeBG(sceneColor, giTex, bindAlbedo)
	if err != nil {
		return err
	}

	slot, err := p.ensureRingSlots(1)
	if err != nil {
		return err
	}
	cbuf := p.uniScratch[:ssgiCompositeUniformSize]
	ssgiPutFloat32(cbuf, 0, hasAlbedo)
	ssgiPutFloat32(cbuf, 4, scale)
	ssgiPutFloat32(cbuf, 8, 0)
	ssgiPutFloat32(cbuf, 12, 0)
	if p.stageUniformSlot(slot, cbuf) {
		p.flushUniformSlots(slot, 1)
	}

	p.singleAtt[0] = gpu.ColorAttachment{
		Texture: dst,
		LoadOp:  gpu.LoadClear,
		StoreOp: gpu.StoreStore,
	}
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            p.compLabel,
		ColorAttachments: p.singleAtt[:],
	})
	pass.SetPipeline(pipe)
	p.dynOff[0] = uint32(uint64(slot) * p.ringStride)
	pass.SetBindGroup(0, p.ringGroup, p.dynOff[:]...)
	pass.SetBindGroup(1, bg)
	pass.Draw(3, 0)
	pass.End()
	return nil
}

// Close releases all GPU resources and resource-registry entries owned by p.
// It is nil-safe and safe to call more than once.
func (p *SSGIPass) Close() error {
	if p == nil || p.closed {
		return nil
	}
	p.closed = true
	p.outputTex = nil
	p.hasOutput = false

	p.retireExternalCaches()
	p.flushRetired()

	if p.targets != nil {
		p.targets.closeAll()
		p.targets = nil
	}
	if p.ringGroup != nil {
		_ = p.ringGroup.Close()
		p.ringGroup = nil
	}
	if p.ringBuf != nil {
		_ = p.ringBuf.Close()
		p.ringBuf = nil
	}
	untrackGPUResource(p.ringTrackID)
	p.ringTrackID = 0
	p.ringShadow = nil
	p.ringUploaded = nil
	disposeScope(p.ringScope)
	p.ringScope = nil

	for i := range p.compPipes {
		if p.compPipes[i].pipe != nil {
			_ = p.compPipes[i].pipe.Close()
		}
	}
	p.compPipes = nil

	p.baseTracked.release()
	err := postCloseAll(
		p.tracePipe, p.temporalPipe, p.denoisePipe,
		p.uniLayout, p.traceLayout, p.temporalLayout, p.denoiseLayout, p.compLayout,
		p.fallbackNormal, p.fallbackVelocity, p.fallbackWhite, p.fallbackBlack,
		p.linearSamp, p.nearestSamp,
	)
	p.tracePipe = nil
	p.temporalPipe = nil
	p.denoisePipe = nil
	p.uniLayout = nil
	p.traceLayout = nil
	p.temporalLayout = nil
	p.denoiseLayout = nil
	p.compLayout = nil
	p.fallbackNormal = nil
	p.fallbackVelocity = nil
	p.fallbackWhite = nil
	p.fallbackBlack = nil
	p.linearSamp = nil
	p.nearestSamp = nil

	disposeScope(p.baseScope)
	p.baseScope = nil
	return err
}
