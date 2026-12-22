package render3d

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	taaResourceOwner         = "post_taa"
	taaDefaultJitterPhases   = 16
	taaDefaultBlendFactor    = float32(0.1)
	taaDefaultVarianceGamma  = float32(1.25)
	taaDefaultDisoccThresh   = float32(0.1)
	taaDefaultMaxAge         = float32(16.0)
	taaResolveUniformSize    = 4*64 + 6*16 // 352 bytes
	taaOutputUniformSize     = 32          // 2 * vec4<f32>
	taaRingDefaultCap        = 32
	taaMaxUnframedRet        = 32
	taaMaxCachedBGs          = 16
)

// HaltonJitter returns the 2D Halton (base 2, base 3) sub-pixel jitter offset in
// [-0.5, 0.5] pixels for frameIndex over a 16-phase repeating sequence (1-based
// Halton indexing so frame 0 starts at (0, -1/6) instead of the biased (0, 0) corner).
// Pass the returned offsets to [scene3d.Camera.SetSubPixelJitter] before rendering
// each frame into [TAAPass].
func HaltonJitter(frameIndex uint64) (dx, dy float32) {
	return HaltonJitter2D(frameIndex, taaDefaultJitterPhases)
}

// TAAHistoryFilter selects the history resampling filter used by [TAAPass].
type TAAHistoryFilter uint8

const (
	// TAAFilterCatmullRom resamples history with a sharp 5-tap bicubic Catmull-Rom filter (default).
	TAAFilterCatmullRom TAAHistoryFilter = iota
	// TAAFilterBilinear resamples history with a single hardware bilinear texture fetch.
	TAAFilterBilinear
)

// String returns the canonical name of f ("catmull_rom", "bilinear", or "unknown").
func (f TAAHistoryFilter) String() string {
	switch f {
	case TAAFilterCatmullRom:
		return "catmull_rom"
	case TAAFilterBilinear:
		return "bilinear"
	default:
		return "unknown"
	}
}

// TAAConfig configures [TAAPass] temporal accumulation, neighborhood clipping, and sharpening (#4280).
type TAAConfig struct {
	// BlendFactor is the nominal current-frame weight alpha in (0, 1] on converged static
	// pixels (lower values accumulate more frames). 0 defaults to 0.1.
	BlendFactor float32
	// VarianceClipGamma controls the YCoCg neighborhood variance clipping half-width in [0.5, 4.0]
	// (tighter values reject ghosting aggressively; wider values keep sub-pixel detail). 0 defaults to 1.25.
	VarianceClipGamma float32
	// Sharpness controls optional post-TAA Contrast-Adaptive Sharpening (CAS) in [0, 1].
	// 0 disables sharpening. Sharpening is applied only on output and never fed back into history.
	Sharpness float32
	// HistoryFilter selects 5-tap bicubic Catmull-Rom (default) or bilinear history resampling.
	HistoryFilter TAAHistoryFilter
	// DisocclusionDepthThreshold is the relative view-depth tolerance (or NDC depth delta when
	// camera matrices are unavailable) above which reprojected history is rejected as disoccluded.
	// 0 defaults to 0.1.
	DisocclusionDepthThreshold float32
	// DisableDisocclusion disables depth-based disocclusion rejection (relying purely on YCoCg variance clipping).
	DisableDisocclusion bool
}

// DefaultTAAConfig returns balanced Temporal Anti-Aliasing defaults.
func DefaultTAAConfig() TAAConfig {
	return TAAConfig{
		BlendFactor:                taaDefaultBlendFactor,
		VarianceClipGamma:          taaDefaultVarianceGamma,
		Sharpness:                  0,
		HistoryFilter:              TAAFilterCatmullRom,
		DisocclusionDepthThreshold: taaDefaultDisoccThresh,
	}
}

// Validate checks every field of c and returns an error wrapping [ErrInvalidPostProcess] on invalid values.
func (c TAAConfig) Validate() error {
	if !finite(c.BlendFactor) || c.BlendFactor < 0 || c.BlendFactor > 1 {
		return fmt.Errorf("%w: taa BlendFactor %v must be finite and in [0, 1]", ErrInvalidPostProcess, c.BlendFactor)
	}
	if !finite(c.VarianceClipGamma) || (c.VarianceClipGamma != 0 && (c.VarianceClipGamma < 0.5 || c.VarianceClipGamma > 4.0)) {
		return fmt.Errorf("%w: taa VarianceClipGamma %v must be 0 or in [0.5, 4.0]", ErrInvalidPostProcess, c.VarianceClipGamma)
	}
	if !finite(c.Sharpness) || c.Sharpness < 0 || c.Sharpness > 1 {
		return fmt.Errorf("%w: taa Sharpness %v must be finite and in [0, 1]", ErrInvalidPostProcess, c.Sharpness)
	}
	if c.HistoryFilter != TAAFilterCatmullRom && c.HistoryFilter != TAAFilterBilinear {
		return fmt.Errorf("%w: invalid TAA HistoryFilter %d", ErrInvalidPostProcess, c.HistoryFilter)
	}
	if !finite(c.DisocclusionDepthThreshold) || c.DisocclusionDepthThreshold < 0 {
		return fmt.Errorf("%w: taa DisocclusionDepthThreshold %v must be finite and >= 0", ErrInvalidPostProcess, c.DisocclusionDepthThreshold)
	}
	return nil
}

func (c TAAConfig) normalized() TAAConfig {
	if c.BlendFactor == 0 {
		c.BlendFactor = taaDefaultBlendFactor
	}
	if c.VarianceClipGamma == 0 {
		c.VarianceClipGamma = taaDefaultVarianceGamma
	}
	if c.DisocclusionDepthThreshold == 0 {
		c.DisocclusionDepthThreshold = taaDefaultDisoccThresh
	}
	return c
}

// TAAPassOptions configures [NewTAAPass].
type TAAPassOptions struct {
	// Label prefixes GPU debug labels and Resources() entries.
	Label string
	// Width and Height specify the target dimensions in physical pixels (both > 0).
	Width  uint32
	Height uint32
	// ColorFormat selects the internal ping-pong history format (FormatUndefined defaults
	// to FormatRGBA16Float when supported by dev, else FormatRGBA8Unorm).
	ColorFormat gpu.TextureFormat
	// TargetFormat selects the default output format when drawing to the swapchain (nil dstColor).
	// FormatUndefined defaults to dev.SurfaceFormat() or FormatRGBA8Unorm.
	TargetFormat gpu.TextureFormat
	// ReversedZ enables reversed [1, 0] depth (near -> 1, far -> 0) for 3x3 closest-depth
	// velocity dilation and disocclusion even when ApplyCamera is not called (e.g. standalone
	// callers supplying an explicit VelocityPass texture).
	ReversedZ bool
	// Retained opts GPU resources into automatic recreation after device loss.
	Retained bool
	// Config sets initial TAA accumulation, clipping, and sharpening parameters.
	Config TAAConfig
}

// ============================================================================
// Portable WGSL Shaders (Zero texture_depth_2d Function Parameters)
// ============================================================================

const taaResolveWGSL = postFullscreenVertexWGSL + `
struct TAAUniform {
	inv_view_proj: mat4x4<f32>,
	prev_view_proj: mat4x4<f32>,
	curr_view: mat4x4<f32>,
	prev_view: mat4x4<f32>,
	metrics: vec4<f32>,      // x=1/w, y=1/h, z=w, w=h
	params0: vec4<f32>,      // x=blend_factor, y=clip_gamma, z=disocc_thresh, w=max_age
	jitter_flags: vec4<f32>, // xy=jitter_uv (dx/w, dy/h), z=catmull_rom (0/1), w=has_history (0/1)
	flags0: vec4<f32>,       // x=has_depth, y=has_velocity, z=vel_encoded_u8, w=has_reactive
	flags1: vec4<f32>,       // x=reversed_z, y=has_reproj, z=has_prev_view, w=is_ortho
	flags2: vec4<f32>,       // x=meta_is_u8, y=disable_disocc, z=0, w=0
}

@group(0) @binding(0) var<uniform> u: TAAUniform;
@group(0) @binding(1) var src_color: texture_2d<f32>;
@group(0) @binding(2) var history_tex: texture_2d<f32>;
@group(0) @binding(3) var prev_meta_tex: texture_2d<f32>;
@group(0) @binding(4) var depth_tex: texture_depth_2d;
@group(0) @binding(5) var velocity_tex: texture_2d<f32>;
@group(0) @binding(6) var reactive_tex: texture_2d<f32>;
@group(0) @binding(7) var linear_samp: sampler;
@group(0) @binding(8) var nearest_samp: sampler;

struct TAAResolveOut {
	@location(0) color: vec4<f32>,
	@location(1) meta: vec4<f32>, // r=linear_view_depth (or encoded), g=age (or age/64), b=ndc_depth, a=sky_flag
}

fn taa_scrub(c: vec4<f32>) -> vec4<f32> {
	let r = select(0.0, c.r, c.r >= 0.0 && c.r < 1e20);
	let g = select(0.0, c.g, c.g >= 0.0 && c.g < 1e20);
	let b = select(0.0, c.b, c.b >= 0.0 && c.b < 1e20);
	let a = select(1.0, c.a, c.a >= -1e20 && c.a < 1e20);
	return vec4<f32>(r, g, b, clamp(a, 0.0, 1.0));
}

fn taa_max3(c: vec3<f32>) -> f32 {
	return max(c.r, max(c.g, c.b));
}

fn taa_tonemap(c: vec4<f32>) -> vec4<f32> {
	// Max-channel Karis/Reinhard compression keeps every channel strictly in [0, m/(1+m)]
	// so saturated HDR neighbors (e.g. bright blue beside bright green) can never exceed 1.0
	// in inverse-tonemap space after YCoCg clipping.
	let m = max(taa_max3(c.rgb), 0.0);
	let inv = 1.0 / (1.0 + m);
	return vec4<f32>(c.rgb * inv, c.a);
}

fn taa_inv_tonemap(c: vec4<f32>) -> vec4<f32> {
	let rgb = max(c.rgb, vec3<f32>(0.0, 0.0, 0.0));
	let m = min(taa_max3(rgb), 0.9999);
	let inv = 1.0 / max(1.0 - m, 1e-4);
	return vec4<f32>(rgb * inv, clamp(c.a, 0.0, 1.0));
}

fn taa_rgb_to_ycocg(c: vec3<f32>) -> vec3<f32> {
	let co = c.r - c.b;
	let t = c.b + co * 0.5;
	let cg = c.g - t;
	let y = t + cg * 0.5;
	return vec3<f32>(y, co, cg);
}

fn taa_ycocg_to_rgb(yc: vec3<f32>) -> vec3<f32> {
	let t = yc.x - yc.z * 0.5;
	let g = yc.z + t;
	let b = t - yc.y * 0.5;
	let r = b + yc.y;
	return max(vec3<f32>(r, g, b), vec3<f32>(0.0, 0.0, 0.0));
}

fn taa_clip_aabb(aabb_min: vec3<f32>, aabb_max: vec3<f32>, hist: vec3<f32>) -> vec3<f32> {
	let safe_max = max(aabb_min, aabb_max);
	let center = 0.5 * (safe_max + aabb_min);
	let extents = max(0.5 * (safe_max - aabb_min), vec3<f32>(1e-5, 1e-5, 1e-5));
	let v_clip = hist - center;
	let v_unit = v_clip / extents;
	let a_unit = abs(v_unit);
	let ma_unit = max(a_unit.x, max(a_unit.y, a_unit.z));
	if (ma_unit > 1.0) {
		return clamp(center + v_clip / ma_unit, aabb_min, safe_max);
	}
	return clamp(hist, aabb_min, safe_max);
}

fn taa_unproject_h(screen_uv: vec2<f32>, d: f32) -> vec4<f32> {
	let ndc = vec4<f32>(screen_uv.x * 2.0 - 1.0, 1.0 - screen_uv.y * 2.0, d, 1.0);
	return u.inv_view_proj * ndc;
}

fn taa_world_from_h(wh: vec4<f32>) -> vec3<f32> {
	var w = wh.w;
	if (abs(w) < 1e-12) {
		w = select(-1e-12, 1e-12, w >= 0.0);
	}
	return wh.xyz / w;
}

fn taa_encode_meta(view_depth: f32, age: f32, ndc_d: f32, sky_flag: f32, is_u8: bool) -> vec4<f32> {
	if (is_u8) {
		let d_enc = clamp(max(view_depth, 0.0) / (1.0 + max(view_depth, 0.0)), 0.0, 1.0);
		let a_enc = clamp(age / 64.0, 0.0, 1.0);
		return vec4<f32>(d_enc, a_enc, clamp(ndc_d, 0.0, 1.0), sky_flag);
	}
	return vec4<f32>(clamp(view_depth, -65000.0, 65000.0), age, ndc_d, sky_flag);
}

fn taa_sample_catmull_rom(prev_uv: vec2<f32>) -> vec4<f32> {
	let size = u.metrics.zw;
	let inv = u.metrics.xy;
	let sample_pos = prev_uv * size;
	let tc1 = floor(sample_pos - vec2<f32>(0.5, 0.5)) + vec2<f32>(0.5, 0.5);
	let f = sample_pos - tc1;
	let f2 = f * f;
	let f3 = f2 * f;

	let w0 = f2 - 0.5 * (f3 + f);
	let w1 = 1.5 * f3 - 2.5 * f2 + vec2<f32>(1.0, 1.0);
	let w3 = 0.5 * (f3 - f2);
	let w2 = vec2<f32>(1.0, 1.0) - w0 - w1 - w3;

	let w12 = w1 + w2;
	let tc0 = (tc1 - vec2<f32>(1.0, 1.0)) * inv;
	let tc3 = (tc1 + vec2<f32>(2.0, 2.0)) * inv;
	let tc12 = (tc1 + w2 / max(w12, vec2<f32>(1e-5, 1e-5))) * inv;

	let uv_min = 0.5 * inv;
	let uv_max = max(uv_min, vec2<f32>(1.0, 1.0) - uv_min);

	let s_t = taa_tonemap(taa_scrub(textureSampleLevel(history_tex, linear_samp, clamp(vec2<f32>(tc12.x, tc0.y), uv_min, uv_max), 0.0)));
	let s_l = taa_tonemap(taa_scrub(textureSampleLevel(history_tex, linear_samp, clamp(vec2<f32>(tc0.x, tc12.y), uv_min, uv_max), 0.0)));
	let s_c = taa_tonemap(taa_scrub(textureSampleLevel(history_tex, linear_samp, clamp(vec2<f32>(tc12.x, tc12.y), uv_min, uv_max), 0.0)));
	let s_r = taa_tonemap(taa_scrub(textureSampleLevel(history_tex, linear_samp, clamp(vec2<f32>(tc3.x, tc12.y), uv_min, uv_max), 0.0)));
	let s_b = taa_tonemap(taa_scrub(textureSampleLevel(history_tex, linear_samp, clamp(vec2<f32>(tc12.x, tc3.y), uv_min, uv_max), 0.0)));

	let wt = w12.x * w0.y;
	let wl = w0.x * w12.y;
	let wc = w12.x * w12.y;
	let wr = w3.x * w12.y;
	let wb = w12.x * w3.y;

	let wsum = max(wt + wl + wc + wr + wb, 1e-5);
	let res = (s_t * wt + s_l * wl + s_c * wc + s_r * wr + s_b * wb) / wsum;
	return vec4<f32>(max(res.rgb, vec3<f32>(0.0, 0.0, 0.0)), clamp(res.a, 0.0, 1.0));
}

@fragment
fn fs_taa_resolve(in: PostVertexOut) -> TAAResolveOut {
	var out: TAAResolveOut;
	let inv = u.metrics.xy;
	let uv_min = 0.5 * inv;
	let uv_max = max(uv_min, vec2<f32>(1.0, 1.0) - uv_min);
	let uv = clamp(in.uv, uv_min, uv_max);

	let blend_factor = clamp(u.params0.x, 0.01, 1.0);
	let clip_gamma = clamp(u.params0.y, 0.5, 4.0);
	let disocc_thresh = max(u.params0.z, 1e-4);
	let max_age = max(u.params0.w, 1.0);

	let jitter_uv = u.jitter_flags.xy;
	let use_catmull = u.jitter_flags.z > 0.5;
	let has_history = u.jitter_flags.w > 0.5;

	let has_depth = u.flags0.x > 0.5;
	let has_velocity = u.flags0.y > 0.5;
	let vel_encoded_u8 = u.flags0.z > 0.5;
	let has_reactive = u.flags0.w > 0.5;

	let is_rev = u.flags1.x > 0.5;
	let has_reproj = u.flags1.y > 0.5;
	let has_prev_view = u.flags1.z > 0.5;
	let is_ortho = u.flags1.w > 0.5;

	let meta_is_u8 = u.flags2.x > 0.5;
	let disable_disocc = u.flags2.y > 0.5;

	var center_col = vec4<f32>(0.0, 0.0, 0.0, 1.0);
	var center_tm = vec4<f32>(0.0, 0.0, 0.0, 1.0);
	var m1 = vec3<f32>(0.0, 0.0, 0.0);
	var m2 = vec3<f32>(0.0, 0.0, 0.0);
	var yc_min = vec3<f32>(1e9, 1e9, 1e9);
	var yc_max = vec3<f32>(-1e9, -1e9, -1e9);
	var rgb_min = vec3<f32>(1e9, 1e9, 1e9);
	var rgb_max = vec3<f32>(0.0, 0.0, 0.0);
	var max_tm_ch: f32 = 0.0;

	var best_uv = uv;
	var best_d = select(1.0, 0.0, is_rev);
	var center_d = best_d;
	var near_solid_d = best_d;
	var near_solid_uv = uv;
	var far_d = select(0.0, 1.0, is_rev);
	var far_uv = uv;
	var any_sky = false;
	var any_solid = false;

	if (has_depth) {
		center_d = textureSampleLevel(depth_tex, nearest_samp, uv, 0);
		best_d = center_d;
	}

	for (var dy: i32 = -1; dy <= 1; dy = dy + 1) {
		for (var dx: i32 = -1; dx <= 1; dx = dx + 1) {
			let tap_uv = clamp(uv + vec2<f32>(f32(dx) * inv.x, f32(dy) * inv.y), uv_min, uv_max);
			let col = taa_scrub(textureSampleLevel(src_color, nearest_samp, tap_uv, 0.0));
			let col_tm = taa_tonemap(col);
			let yc = taa_rgb_to_ycocg(col_tm.rgb);
			if (dx == 0 && dy == 0) {
				center_col = col;
				center_tm = col_tm;
			}
			m1 = m1 + yc;
			m2 = m2 + yc * yc;
			yc_min = min(yc_min, yc);
			yc_max = max(yc_max, yc);
			rgb_min = min(rgb_min, col_tm.rgb);
			rgb_max = max(rgb_max, col_tm.rgb);
			max_tm_ch = max(max_tm_ch, taa_max3(col_tm.rgb));

			if (has_depth) {
				let sd = textureSampleLevel(depth_tex, nearest_samp, tap_uv, 0);
				let tap_sky = select(sd >= 0.999999, sd <= 1e-7, is_rev);
				if (tap_sky) {
					any_sky = true;
				} else {
					if (!any_solid) {
						near_solid_d = sd;
						near_solid_uv = tap_uv;
						far_d = sd;
						far_uv = tap_uv;
					} else {
						let closer_solid = select(sd < near_solid_d, sd > near_solid_d, is_rev);
						if (closer_solid) {
							near_solid_d = sd;
							near_solid_uv = tap_uv;
						}
						let farther = select(sd > far_d, sd < far_d, is_rev);
						if (farther) {
							far_d = sd;
							far_uv = tap_uv;
						}
					}
					any_solid = true;
				}
				let closer = select(sd < best_d, sd > best_d, is_rev);
				if (closer) {
					best_d = sd;
					best_uv = tap_uv;
				}
			}
		}
	}

	let cur_is_sky = has_depth && select(center_d >= 0.999999, center_d <= 1e-7, is_rev);
	let sky_flag = select(0.0, 1.0, cur_is_sky);

	var cur_view_depth: f32 = 0.0;
	var near_solid_world = vec3<f32>(0.0, 0.0, 0.0);
	var far_world = vec3<f32>(0.0, 0.0, 0.0);
	let center_unjit_uv = clamp(uv - jitter_uv, vec2<f32>(0.0, 0.0), vec2<f32>(1.0, 1.0));
	let best_unjit_uv = clamp(best_uv - jitter_uv, vec2<f32>(0.0, 0.0), vec2<f32>(1.0, 1.0));
	if (has_depth && has_reproj) {
		if (!cur_is_sky) {
			let cw = taa_world_from_h(taa_unproject_h(center_unjit_uv, center_d));
			let cv = (u.curr_view * vec4<f32>(cw, 1.0)).xyz;
			if (is_ortho) {
				cur_view_depth = clamp(-cv.z, -65000.0, 65000.0);
			} else {
				cur_view_depth = clamp(-cv.z, 1e-4, 65000.0);
			}
		}
		if (any_solid) {
			let near_unjit_uv = clamp(near_solid_uv - jitter_uv, vec2<f32>(0.0, 0.0), vec2<f32>(1.0, 1.0));
			let far_unjit_uv = clamp(far_uv - jitter_uv, vec2<f32>(0.0, 0.0), vec2<f32>(1.0, 1.0));
			near_solid_world = taa_world_from_h(taa_unproject_h(near_unjit_uv, near_solid_d));
			far_world = taa_world_from_h(taa_unproject_h(far_unjit_uv, far_d));
		}
	}

	if (!has_history) {
		out.color = center_col;
		out.meta = taa_encode_meta(cur_view_depth, 1.0, center_d, sky_flag, meta_is_u8);
		return out;
	}

	// Resolve 2D screen-space velocity (currUV - prevUV) at the 3x3 depth-dilated closest texel.
	var vel = vec2<f32>(0.0, 0.0);
	var reproj_ok = true;
	if (has_velocity) {
		var raw_vel = textureSampleLevel(velocity_tex, nearest_samp, best_uv, 0.0).xy;
		if (vel_encoded_u8) {
			raw_vel = (raw_vel - vec2<f32>(128.0 / 255.0, 128.0 / 255.0)) * (255.0 / 127.0);
		}
		vel = vec2<f32>(
			select(0.0, raw_vel.x, raw_vel.x > -10.0 && raw_vel.x < 10.0),
			select(0.0, raw_vel.y, raw_vel.y > -10.0 && raw_vel.y < 10.0),
		);
	} else if (has_depth && has_reproj) {
		let best_is_sky = select(best_d >= 0.999999, best_d <= 1e-7, is_rev);
		if (!(best_is_sky && is_ortho)) {
			let world_h = taa_unproject_h(best_unjit_uv, best_d);
			var reproj_h = world_h;
			var valid_h = true;
			if (best_is_sky && abs(world_h.w) >= 1e-6) {
				let eye_h = u.inv_view_proj * vec4<f32>(0.0, 0.0, 1.0, 0.0);
				if (abs(eye_h.w) > 1e-6) {
					reproj_h = vec4<f32>(world_h.xyz / world_h.w - eye_h.xyz / eye_h.w, 0.0);
				} else {
					valid_h = false;
				}
			}
			if (valid_h) {
				let prev_clip = u.prev_view_proj * reproj_h;
				if (prev_clip.w > 1e-5) {
					let prev_ndc = prev_clip.xy / prev_clip.w;
					let prev_screen = vec2<f32>(prev_ndc.x * 0.5 + 0.5, 0.5 - prev_ndc.y * 0.5);
					vel = best_unjit_uv - prev_screen;
				} else {
					reproj_ok = false;
				}
			}
		}
	}

	let prev_uv = in.uv - vel;
	if (!reproj_ok || prev_uv.x < 0.0 || prev_uv.x > 1.0 || prev_uv.y < 0.0 || prev_uv.y > 1.0) {
		out.color = center_col;
		out.meta = taa_encode_meta(cur_view_depth, 1.0, center_d, sky_flag, meta_is_u8);
		return out;
	}

	let prev_meta = textureSampleLevel(prev_meta_tex, nearest_samp, prev_uv, 0.0);
	var prev_depth = prev_meta.r;
	var prev_age = prev_meta.g;
	if (meta_is_u8) {
		let enc_d = clamp(prev_meta.r, 0.0, 0.9999);
		prev_depth = enc_d / max(1.0 - enc_d, 1e-4);
		prev_age = prev_meta.g * 64.0;
	}
	prev_age = clamp(prev_age, 0.0, max_age);
	let prev_ndc_d = prev_meta.b;
	let prev_is_sky = prev_meta.a > 0.5;

	var disoccluded = prev_age < 0.5;
	if (!disoccluded && !disable_disocc && has_depth) {
		if (!any_solid && !prev_is_sky) {
			disoccluded = true;
		} else if (!any_sky && prev_is_sky) {
			disoccluded = true;
		} else if (any_solid && !prev_is_sky) {
			if (has_reproj && has_prev_view && !meta_is_u8 && (is_ortho || prev_depth > 1e-4)) {
				let pv_near = (u.prev_view * vec4<f32>(near_solid_world, 1.0)).xyz;
				let pv_far = (u.prev_view * vec4<f32>(far_world, 1.0)).xyz;
				var z_near: f32;
				var z_far: f32;
				if (is_ortho) {
					z_near = clamp(-pv_near.z, -65000.0, 65000.0);
					z_far = clamp(-pv_far.z, -65000.0, 65000.0);
				} else {
					z_near = clamp(-pv_near.z, 1e-4, 65000.0);
					z_far = clamp(-pv_far.z, 1e-4, 65000.0);
				}
				let lo_z = min(z_near, z_far);
				let hi_z = max(z_near, z_far);
				let dist_z = max(0.0, max(lo_z - prev_depth, prev_depth - hi_z));
				let scale_z = select(max(lo_z, 0.1), max(abs(lo_z), 1.0), is_ortho);
				let rel_dz = dist_z / scale_z;
				if (rel_dz > disocc_thresh) {
					disoccluded = true;
				}
			} else {
				let lo_d = min(near_solid_d, far_d);
				let hi_d = max(near_solid_d, far_d);
				let dist_d = max(0.0, max(lo_d - prev_ndc_d, prev_ndc_d - hi_d));
				if (dist_d > disocc_thresh * 0.5) {
					disoccluded = true;
				}
			}
		}
	}

	var reactive: f32 = 0.0;
	if (has_reactive) {
		let r_raw = textureSampleLevel(reactive_tex, linear_samp, uv, 0.0).r;
		reactive = select(0.0, clamp(r_raw, 0.0, 1.0), r_raw >= 0.0 && r_raw < 1e20);
	}

	if (disoccluded || reactive >= 0.999) {
		out.color = center_col;
		out.meta = taa_encode_meta(cur_view_depth, 1.0, center_d, sky_flag, meta_is_u8);
		return out;
	}

	var hist_tm: vec4<f32>;
	if (use_catmull) {
		hist_tm = taa_sample_catmull_rom(prev_uv);
	} else {
		hist_tm = taa_tonemap(taa_scrub(textureSampleLevel(history_tex, linear_samp, clamp(prev_uv, uv_min, uv_max), 0.0)));
	}

	// 3x3 YCoCg variance clipping with motion-adaptive tightening.
	let vel_px = length(vel * u.metrics.zw);
	let motion_t = clamp(vel_px * 0.25, 0.0, 1.0);
	let eff_gamma = mix(clip_gamma, max(0.75, clip_gamma * 0.6), motion_t);

	let mean = m1 * (1.0 / 9.0);
	let variance = max(m2 * (1.0 / 9.0) - mean * mean, vec3<f32>(0.0, 0.0, 0.0));
	let sigma = sqrt(variance) * eff_gamma;
	let clip_lo = max(yc_min, mean - sigma);
	let clip_hi = max(clip_lo, min(yc_max, mean + sigma));

	let hist_yc = taa_rgb_to_ycocg(hist_tm.rgb);
	let clipped_yc = taa_clip_aabb(clip_lo, clip_hi, hist_yc);
	let safe_rgb_max = max(rgb_min, rgb_max);
	let clipped_rgb = clamp(taa_ycocg_to_rgb(clipped_yc), rgb_min, safe_rgb_max);

	let next_age = min(prev_age + 1.0, max_age);
	var alpha = max(blend_factor, 1.0 / max(next_age, 1.0));
	alpha = max(alpha, mix(0.0, 0.15, motion_t));
	alpha = clamp(mix(alpha, 1.0, reactive), 0.01, 1.0);
	let final_age = mix(next_age, 1.0, reactive);

	var blended_rgb = mix(clipped_rgb, center_tm.rgb, alpha);
	let max_cap = min(max_tm_ch, 0.9999);
	let blend_max = taa_max3(blended_rgb);
	if (blend_max > max_cap && blend_max > 1e-6) {
		blended_rgb = blended_rgb * (max_cap / blend_max);
	}
	let blended_tm = vec4<f32>(
		blended_rgb,
		mix(hist_tm.a, center_tm.a, alpha),
	);
	out.color = taa_inv_tonemap(blended_tm);
	out.meta = taa_encode_meta(cur_view_depth, final_age, center_d, sky_flag, meta_is_u8);
	return out;
}
`

const taaOutputWGSL = postFullscreenVertexWGSL + `
struct TAAOutputUniform {
	inv_size_sharp: vec4<f32>, // x=1/w, y=1/h, z=sharpness [0..1], w=srgb_to_linear (0/1)
	uv_bounds: vec4<f32>,      // xy=uv_min, zw=uv_max
}

@group(0) @binding(0) var<uniform> u: TAAOutputUniform;
@group(0) @binding(1) var src_tex: texture_2d<f32>;
@group(0) @binding(2) var nearest_samp: sampler;

fn taa_out_scrub(c: vec4<f32>) -> vec4<f32> {
	let r = select(0.0, c.r, c.r >= 0.0 && c.r < 1e20);
	let g = select(0.0, c.g, c.g >= 0.0 && c.g < 1e20);
	let b = select(0.0, c.b, c.b >= 0.0 && c.b < 1e20);
	let a = select(1.0, c.a, c.a >= -1e20 && c.a < 1e20);
	return vec4<f32>(r, g, b, clamp(a, 0.0, 1.0));
}

fn taa_srgb_to_linear(x: f32) -> f32 {
	let c = clamp(x, 0.0, 1.0);
	if (c <= 0.04045) {
		return c / 12.92;
	}
	return pow((c + 0.055) / 1.055, 2.4);
}

@fragment
fn fs_taa_output(in: PostVertexOut) -> @location(0) vec4<f32> {
	let uv_min = u.uv_bounds.xy;
	let uv_max = u.uv_bounds.zw;
	let uv = clamp(in.uv, uv_min, uv_max);
	let c = taa_out_scrub(textureSampleLevel(src_tex, nearest_samp, uv, 0.0));
	let sharp = clamp(u.inv_size_sharp.z, 0.0, 1.0);

	var out_rgb = c.rgb;
	if (sharp > 1e-4) {
		let tx = u.inv_size_sharp.x;
		let ty = u.inv_size_sharp.y;
		let n = taa_out_scrub(textureSampleLevel(src_tex, nearest_samp, clamp(uv + vec2<f32>(0.0, -ty), uv_min, uv_max), 0.0)).rgb;
		let s = taa_out_scrub(textureSampleLevel(src_tex, nearest_samp, clamp(uv + vec2<f32>(0.0,  ty), uv_min, uv_max), 0.0)).rgb;
		let e = taa_out_scrub(textureSampleLevel(src_tex, nearest_samp, clamp(uv + vec2<f32>( tx, 0.0), uv_min, uv_max), 0.0)).rgb;
		let w_col = taa_out_scrub(textureSampleLevel(src_tex, nearest_samp, clamp(uv + vec2<f32>(-tx, 0.0), uv_min, uv_max), 0.0)).rgb;

		let mn5 = min(min(min(n, s), min(e, w_col)), c.rgb);
		let mx5 = max(max(max(n, s), max(e, w_col)), c.rgb);
		let safe_mx5 = max(mn5, mx5);

		let peak = max(1.0, max(safe_mx5.r, max(safe_mx5.g, safe_mx5.b)));
		let inv_peak = 1.0 / peak;
		let lb = dot(n, vec3<f32>(0.299, 0.587, 0.114)) * inv_peak;
		let ld = dot(w_col, vec3<f32>(0.299, 0.587, 0.114)) * inv_peak;
		let le = dot(c.rgb, vec3<f32>(0.299, 0.587, 0.114)) * inv_peak;
		let lf = dot(e, vec3<f32>(0.299, 0.587, 0.114)) * inv_peak;
		let lh = dot(s, vec3<f32>(0.299, 0.587, 0.114)) * inv_peak;

		let mn4 = min(min(lb, ld), min(lf, lh));
		let mx4 = max(max(lb, ld), max(lf, lh));
		let mn4_e = min(mn4, le);
		let mx4_e = max(mx4, le);

		let hit_min = mn4_e / max(4.0 * mx4_e, 1e-5);
		let hit_max = (1.0 - mx4_e) / max(4.0 * (1.0 - mn4_e), 1e-5);
		let lobe = clamp(min(hit_min, hit_max), 0.0, 0.1875) * sharp;
		let weight = -lobe;
		let denom = max(1.0 + 4.0 * weight, 1e-4);
		out_rgb = clamp((c.rgb + weight * (n + s + e + w_col)) / denom, mn5, safe_mx5);
	}

	if (u.inv_size_sharp.w > 0.5) {
		let lin = vec3<f32>(
			taa_srgb_to_linear(out_rgb.r),
			taa_srgb_to_linear(out_rgb.g),
			taa_srgb_to_linear(out_rgb.b),
		);
		return vec4<f32>(lin, c.a);
	}
	return vec4<f32>(out_rgb, c.a);
}
`

// ============================================================================
// TAAPass
// ============================================================================

type taaPipeEntry struct {
	format  gpu.TextureFormat
	pipe    *gpu.Pipeline
	trackID uint64
}

type taaBGKey struct {
	tex0  *gpu.Texture
	ep0   uint32
	tex1  *gpu.Texture
	ep1   uint32
	tex2  *gpu.Texture
	ep2   uint32
	tex3  *gpu.Texture
	ep3   uint32
	tex4  *gpu.Texture
	ep4   uint32
	tex5  *gpu.Texture
	ep5   uint32
	buf   *gpu.Buffer
	bufEp uint32
	kind  uint8 // 1 = resolve, 2 = output
}

type taaBGEntry struct {
	key   taaBGKey
	group *gpu.BindGroup
	scope *core.Scope
}

type taaRetired struct {
	scope *core.Scope
	buf   *gpu.Buffer
	rt    *gpu.RenderTarget
	bg    *gpu.BindGroup
}

// TAAPass executes Temporal Anti-Aliasing with ping-pong history buffers, 3x3 closest-depth
// velocity dilation, optional screen-space velocity texture (or homogeneous depth-reprojection
// fallback), 3x3 YCoCg variance clipping in tone-compressed HDR space, 5-tap Catmull-Rom
// (or bilinear) history resampling, depth-range disocclusion rejection, optional reactive mask,
// and optional output-only CAS sharpening (#4280).
//
// TAAPass implements [PostPass] so it plugs directly into [PostComposer] and can also be
// called standalone via [TAAPass.Apply] or [TAAPass.ApplyWithReactive].
type TAAPass struct {
	cx             *core.Scope
	baseScope      *core.Scope
	dev            *gpu.Device
	label          string
	name           string
	resolveLbl     string
	outputLbl      string
	resolveBGLbl   string
	outputBGLbl    string
	fallbackClrLbl string
	width          uint32
	height         uint32
	colorFormat    gpu.TextureFormat
	metaFormat     gpu.TextureFormat
	targetFormat   gpu.TextureFormat
	retained       bool
	enabled        bool
	cfg            TAAConfig

	vb                *gpu.Buffer
	linearSamp        *gpu.Sampler
	nearestSamp       *gpu.Sampler
	fallbackTex       *gpu.Texture
	fallbackRT        *gpu.RenderTarget
	fallbackDep       *gpu.Texture
	fallbackDepInited bool
	fallbackDepEpoch  uint32

	resolveLayout *gpu.BindGroupLayout
	outputLayout  *gpu.BindGroupLayout
	resolvePipe   *gpu.Pipeline
	outputMod     *gpu.ShaderModule
	outputPipes   []taaPipeEntry

	ringScope       *core.Scope
	ringBuf         *gpu.Buffer
	ringTrackID     uint64
	ringAlign       uint64
	ringCap         int
	ringCursor      int
	ringShadow      []byte
	ringShadowValid []bool
	ringShadowEpoch uint32
	frameStarted    bool

	targetScope *core.Scope
	historyRT   [2]*gpu.RenderTarget
	metaRT      [2]*gpu.RenderTarget
	targetTrack  trackedResourceSet
	historyIdx   int
	hasHistory   bool
	historyEpoch uint32

	// Camera state for velocity fallback and depth disocclusion.
	currViewProj math3d.Mat4
	prevViewProj math3d.Mat4
	invViewProj  math3d.Mat4
	currView     math3d.Mat4
	prevView     math3d.Mat4
	jitterPx     math3d.Vec2
	reversedZ    bool
	isOrtho      bool
	hasCamera    bool
	hasPrevCam   bool
	hasView      bool
	hasPrevView  bool
	camApplied   bool

	bgCache    []taaBGEntry
	retired    []taaRetired
	baseTrk    trackedResourceSet
	resolveBuf [taaResolveUniformSize]byte
	outputBuf  [taaOutputUniformSize]byte
	dynOff     [1]uint32
	mrtAtt     [2]gpu.ColorAttachment
	outAtt     [1]gpu.ColorAttachment
	fbAtt      [1]gpu.ColorAttachment
	fbDepthAtt gpu.DepthStencilAttachment
	closed     bool
}

func taaResolveHistoryFormat(dev *gpu.Device, f gpu.TextureFormat) (gpu.TextureFormat, error) {
	if f == gpu.FormatUndefined {
		if dev != nil && dev.SupportsFormat(gpu.FormatRGBA16Float) {
			return gpu.FormatRGBA16Float, nil
		}
		return gpu.FormatRGBA8Unorm, nil
	}
	return postResolveColorFormat(f)
}

// NewTAAPass compiles the TAA resolve and output/CAS shaders and allocates scope-owned
// ping-pong history and metadata targets on dev scoped to cx.
func NewTAAPass(cx *core.Scope, dev *gpu.Device, opts TAAPassOptions) (*TAAPass, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidPostProcess)
	}
	if err := postValidateSize(opts.Width, opts.Height); err != nil {
		return nil, err
	}
	if maxDim := dev.Limits().MaxTextureDimension2D; maxDim > 0 && (opts.Width > maxDim || opts.Height > maxDim) {
		return nil, fmt.Errorf("%w: taa dimensions %dx%d exceed MaxTextureDimension2D %d", ErrInvalidPostProcess, opts.Width, opts.Height, maxDim)
	}
	if err := opts.Config.Validate(); err != nil {
		return nil, err
	}
	colorFmt, err := taaResolveHistoryFormat(dev, opts.ColorFormat)
	if err != nil {
		return nil, err
	}
	targetFmt, err := postResolveOutputFormat(dev, opts.TargetFormat)
	if err != nil {
		return nil, err
	}
	metaFmt := gpu.FormatRGBA8Unorm
	if dev.SupportsFormat(gpu.FormatRGBA16Float) {
		metaFmt = gpu.FormatRGBA16Float
	}

	resolveMod, err := compileCachedWGSL(taaResolveWGSL)
	if err != nil {
		return nil, fmt.Errorf("render3d: compile TAA resolve shader: %w", err)
	}
	outputMod, err := compileCachedWGSL(taaOutputWGSL)
	if err != nil {
		return nil, fmt.Errorf("render3d: compile TAA output shader: %w", err)
	}

	label := opts.Label
	if label == "" {
		label = "render3d.taa"
	}
	minAlign := uint64(dev.Limits().MinUniformBufferAlignment)
	if minAlign < 256 {
		minAlign = 256
	}
	ringAlign := ((taaResolveUniformSize + minAlign - 1) / minAlign) * minAlign

	baseScope := ownedChildScope(cx)
	p := &TAAPass{
		cx:             cx,
		baseScope:      baseScope,
		dev:            dev,
		label:          label,
		name:           "taa",
		resolveLbl:     label + ".resolve",
		outputLbl:      label + ".output",
		resolveBGLbl:   label + ".resolve.bg",
		outputBGLbl:    label + ".output.bg",
		fallbackClrLbl: label + ".fallback_depth_init",
		width:          opts.Width,
		height:         opts.Height,
		colorFormat:    colorFmt,
		metaFormat:     metaFmt,
		targetFormat:   targetFmt,
		retained:       opts.Retained,
		reversedZ:      opts.ReversedZ,
		enabled:        true,
		cfg:            opts.Config.normalized(),
		outputMod:      outputMod,
		ringAlign:      ringAlign,
		ringCap:        taaRingDefaultCap,
	}

	runInScope(baseScope, func() {
		p.vb, err = createPostFullscreenVB(baseScope, dev, opts.Retained)
		if err != nil {
			return
		}
		p.baseTrk.add(baseScope, GPUResource{Label: label + ".vb", Kind: GPUResourceBuffer, Bytes: p.vb.Size(), Owner: taaResourceOwner})

		p.linearSamp, err = dev.CreateSampler(baseScope, gpu.SamplerDesc{
			Label:        label + ".linear",
			MinFilter:    gpu.FilterLinear,
			MagFilter:    gpu.FilterLinear,
			MipmapFilter: gpu.FilterLinear,
			AddressU:     gpu.AddressClampToEdge,
			AddressV:     gpu.AddressClampToEdge,
			AddressW:     gpu.AddressClampToEdge,
			Retained:     opts.Retained,
		})
		if err != nil {
			return
		}

		p.nearestSamp, err = dev.CreateSampler(baseScope, gpu.SamplerDesc{
			Label:        label + ".nearest",
			MinFilter:    gpu.FilterNearest,
			MagFilter:    gpu.FilterNearest,
			MipmapFilter: gpu.FilterNearest,
			AddressU:     gpu.AddressClampToEdge,
			AddressV:     gpu.AddressClampToEdge,
			AddressW:     gpu.AddressClampToEdge,
			Retained:     opts.Retained,
		})
		if err != nil {
			return
		}

		p.fallbackTex, err = dev.CreateTexture(baseScope, gpu.TextureDesc{
			Label:     label + ".fallback_color",
			Dimension: gpu.Dim2D,
			Width:     1,
			Height:    1,
			MipLevels: 1,
			Format:    gpu.FormatRGBA8Unorm,
			Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
			Retained:  opts.Retained,
		})
		if err != nil {
			return
		}
		p.baseTrk.add(baseScope, GPUResource{
			Label:  label + ".fallback_color",
			Kind:   GPUResourceTexture,
			Bytes:  gpu.FormatRGBA8Unorm.ByteSize(1, 1),
			Format: gpu.FormatRGBA8Unorm.String(),
			Owner:  taaResourceOwner,
		})
		zeroPx := [4]byte{0, 0, 0, 0}
		dev.WriteTextureMip(p.fallbackTex, 0, 0, zeroPx[:], 4)

		p.fallbackRT, err = dev.CreateRenderTarget(baseScope, gpu.RenderTargetDesc{
			Label:       label + ".fallback_depth",
			Width:       1,
			Height:      1,
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth32Float,
			Retained:    opts.Retained,
		})
		if err != nil {
			return
		}
		p.baseTrk.addRenderTarget(baseScope, label+".fallback_depth", taaResourceOwner, 1, 1, gpu.FormatRGBA8Unorm, gpu.FormatDepth32Float, 1)
		p.fallbackDep = p.fallbackRT.Depth

		p.resolveLayout, err = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label: label + ".resolve.layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 5, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 6, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 7, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				{Binding: 8, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
			Retained: opts.Retained,
		})
		if err != nil {
			return
		}

		p.outputLayout, err = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label: label + ".output.layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
			Retained: opts.Retained,
		})
		if err != nil {
			return
		}

		p.resolvePipe, err = dev.CreatePipeline(baseScope, gpu.PipelineDesc{
			Label:         label + ".resolve.pipe",
			Vertex:        gpu.ShaderStage{Module: resolveMod, EntryPoint: "vs_post"},
			Fragment:      gpu.ShaderStage{Module: resolveMod, EntryPoint: "fs_taa_resolve"},
			Layouts:       []*gpu.BindGroupLayout{p.resolveLayout},
			VertexBuffers: []gpu.VertexBufferLayout{postFullscreenVertexLayout()},
			Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, CullMode: gpu.CullNone},
			Targets: []gpu.ColorTargetState{
				{Format: colorFmt, WriteMask: gpu.ColorWriteAll},
				{Format: metaFmt, WriteMask: gpu.ColorWriteAll},
			},
			Retained: opts.Retained,
		})
		if err != nil {
			return
		}
		p.baseTrk.addPipeline(baseScope, label+".resolve.pipe", taaResourceOwner)
	})
	if err != nil {
		_ = p.Close()
		return nil, err
	}

	if err := p.initRing(dev); err != nil {
		_ = p.Close()
		return nil, err
	}
	if _, err := p.outputPipelineFor(dev, targetFmt); err != nil {
		_ = p.Close()
		return nil, err
	}
	if err := p.allocTargets(dev, opts.Width, opts.Height, false); err != nil {
		_ = p.Close()
		return nil, err
	}

	if baseScope != nil {
		runInScope(baseScope, func() {
			baseScope.Cleanup(func() {
				_ = p.Close()
			})
		})
	}
	return p, nil
}

func (p *TAAPass) initRing(dev *gpu.Device) error {
	sc := ownedChildScope(p.baseScope)
	total := uint64(p.ringCap) * p.ringAlign
	var (
		buf *gpu.Buffer
		err error
	)
	runInScope(sc, func() {
		buf, err = dev.CreateBuffer(sc, gpu.BufferDesc{
			Label:    p.label + ".ring",
			Size:     total,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: p.retained,
		})
	})
	if err != nil {
		disposeScope(sc)
		return err
	}
	runInScope(p.baseScope, func() {
		p.ringTrackID = trackGPUResource(p.baseScope, GPUResource{
			Label: p.label + ".ring",
			Kind:  GPUResourceBuffer,
			Bytes: total,
			Owner: taaResourceOwner,
		})
	})
	p.ringScope = sc
	p.ringBuf = buf
	p.ringCursor = 0
	p.ringShadow = make([]byte, total)
	p.ringShadowValid = make([]bool, p.ringCap)
	p.ringShadowEpoch = buf.Epoch()
	return nil
}

func (p *TAAPass) allocRingSlot(dev *gpu.Device) (*gpu.Buffer, uint32, int, error) {
	if p.ringBuf == nil || !p.ringBuf.Valid() {
		return nil, 0, 0, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: TAA uniform ring is not valid"}
	}
	if p.ringCursor >= p.ringCap {
		if !p.frameStarted && p.ringCap >= 256 {
			p.ringCursor = 0
		} else {
			newCap := p.ringCap * 2
			if newCap < taaRingDefaultCap {
				newCap = taaRingDefaultCap
			}
			newBytes := uint64(newCap) * p.ringAlign
			nextSc := ownedChildScope(p.baseScope)
			var (
				nextBuf *gpu.Buffer
				err     error
			)
			runInScope(nextSc, func() {
				nextBuf, err = dev.CreateBuffer(nextSc, gpu.BufferDesc{
					Label:    p.label + ".ring",
					Size:     newBytes,
					Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
					Retained: p.retained,
				})
			})
			if err != nil {
				disposeScope(nextSc)
				return nil, 0, 0, err
			}
			p.retire(taaRetired{buf: p.ringBuf, scope: p.ringScope})
			for i := range p.bgCache {
				p.retire(taaRetired{bg: p.bgCache[i].group, scope: p.bgCache[i].scope})
				p.bgCache[i] = taaBGEntry{}
			}
			p.bgCache = p.bgCache[:0]
			p.ringScope = nextSc
			p.ringBuf = nextBuf
			p.ringCap = newCap
			p.ringCursor = 0
			p.ringShadow = make([]byte, newBytes)
			p.ringShadowValid = make([]bool, newCap)
			p.ringShadowEpoch = nextBuf.Epoch()
			updateGPUResource(p.ringTrackID, GPUResource{
				Label: p.label + ".ring",
				Kind:  GPUResourceBuffer,
				Bytes: newBytes,
				Owner: taaResourceOwner,
			})
		}
	}
	if ep := p.ringBuf.Epoch(); ep != p.ringShadowEpoch {
		clear(p.ringShadowValid)
		p.ringShadowEpoch = ep
	}
	slot := p.ringCursor
	off := uint32(uint64(slot) * p.ringAlign)
	p.ringCursor++
	return p.ringBuf, off, slot, nil
}

func (p *TAAPass) writeRingSlot(dev *gpu.Device, buf *gpu.Buffer, off uint32, slot int, data []byte) {
	base := uint64(slot) * p.ringAlign
	end := base + uint64(len(data))
	if slot < len(p.ringShadowValid) && p.ringShadowValid[slot] && bytes.Equal(p.ringShadow[base:end], data) {
		return
	}
	dev.WriteBuffer(buf, uint64(off), data)
	if slot < len(p.ringShadowValid) && end <= uint64(len(p.ringShadow)) {
		copy(p.ringShadow[base:end], data)
		p.ringShadowValid[slot] = true
	}
}

func (p *TAAPass) allocTargets(dev *gpu.Device, w, h uint32, deferOld bool) error {
	nextScope := ownedChildScope(p.baseScope)
	var (
		hist      [2]*gpu.RenderTarget
		meta      [2]*gpu.RenderTarget
		nextTrack trackedResourceSet
		err       error
	)
	runInScope(nextScope, func() {
		for i := range 2 {
			lbl := fmt.Sprintf("%s.history.%d", p.label, i)
			hist[i], err = dev.CreateRenderTarget(nextScope, gpu.RenderTargetDesc{
				Label:       lbl,
				Width:       w,
				Height:      h,
				ColorFormat: p.colorFormat,
				Retained:    p.retained,
			})
			if err != nil {
				return
			}
			nextTrack.addRenderTarget(nextScope, lbl, taaResourceOwner, w, h, p.colorFormat, gpu.FormatUndefined, 1)

			mlbl := fmt.Sprintf("%s.meta.%d", p.label, i)
			meta[i], err = dev.CreateRenderTarget(nextScope, gpu.RenderTargetDesc{
				Label:       mlbl,
				Width:       w,
				Height:      h,
				ColorFormat: p.metaFormat,
				Retained:    p.retained,
			})
			if err != nil {
				return
			}
			nextTrack.addRenderTarget(nextScope, mlbl, taaResourceOwner, w, h, p.metaFormat, gpu.FormatUndefined, 1)
		}
	})
	if err != nil {
		nextTrack.release()
		_ = postCloseAll(hist[0], hist[1], meta[0], meta[1])
		disposeScope(nextScope)
		return err
	}

	if p.historyRT[0] != nil || p.historyRT[1] != nil {
		if deferOld {
			for i := range 2 {
				if p.historyRT[i] != nil {
					p.retire(taaRetired{rt: p.historyRT[i]})
				}
				if p.metaRT[i] != nil {
					p.retire(taaRetired{rt: p.metaRT[i]})
				}
			}
			if p.targetScope != nil {
				p.retire(taaRetired{scope: p.targetScope})
			}
			p.targetTrack.release()
		} else {
			p.targetTrack.release()
			_ = postCloseAll(p.historyRT[0], p.historyRT[1], p.metaRT[0], p.metaRT[1])
			disposeScope(p.targetScope)
		}
		for i := range p.bgCache {
			p.retire(taaRetired{bg: p.bgCache[i].group, scope: p.bgCache[i].scope})
			p.bgCache[i] = taaBGEntry{}
		}
		p.bgCache = p.bgCache[:0]
	}

	p.targetScope = nextScope
	p.historyRT = hist
	p.metaRT = meta
	p.targetTrack = nextTrack
	p.width = w
	p.height = h
	p.historyIdx = 0
	p.hasHistory = false
	return nil
}

func (p *TAAPass) outputPipelineFor(dev *gpu.Device, dstFmt gpu.TextureFormat) (*gpu.Pipeline, error) {
	if dstFmt == gpu.FormatUndefined {
		dstFmt = p.targetFormat
	}
	for i := range p.outputPipes {
		if p.outputPipes[i].format == dstFmt && p.outputPipes[i].pipe.Valid() {
			return p.outputPipes[i].pipe, nil
		}
	}
	pipeLabel := p.label + ".output.pipe." + dstFmt.String()
	var (
		pipe    *gpu.Pipeline
		trackID uint64
		err     error
	)
	runInScope(p.baseScope, func() {
		pipe, err = createPostPipelineRetained(p.baseScope, dev, pipeLabel, p.outputMod, "fs_taa_output", p.outputLayout, dstFmt, p.retained)
		if err == nil {
			trackID = trackGPUPipeline(p.baseScope, pipeLabel, taaResourceOwner)
		}
	})
	if err != nil {
		return nil, err
	}
	for i := range p.outputPipes {
		if p.outputPipes[i].format == dstFmt {
			untrackGPUResource(p.outputPipes[i].trackID)
			if p.outputPipes[i].pipe != nil {
				_ = p.outputPipes[i].pipe.Close()
			}
			p.outputPipes[i] = taaPipeEntry{format: dstFmt, pipe: pipe, trackID: trackID}
			return pipe, nil
		}
	}
	p.outputPipes = append(p.outputPipes, taaPipeEntry{format: dstFmt, pipe: pipe, trackID: trackID})
	return pipe, nil
}

func (p *TAAPass) lookupBG(key taaBGKey) (*gpu.BindGroup, int) {
	staleIdx := -1
	for i := range p.bgCache {
		if p.bgCache[i].key == key {
			if p.bgCache[i].group.Valid() {
				return p.bgCache[i].group, -1
			}
			return nil, i
		}
		if staleIdx < 0 && !p.bgCache[i].group.Valid() {
			staleIdx = i
		}
	}
	return nil, staleIdx
}

func (p *TAAPass) storeBG(dev *gpu.Device, key taaBGKey, staleIdx int, label string, layout *gpu.BindGroupLayout, entries []gpu.BindGroupEntry) (*gpu.BindGroup, error) {
	sc := ownedChildScope(p.baseScope)
	var (
		bg  *gpu.BindGroup
		err error
	)
	runInScope(sc, func() {
		bg, err = dev.CreateBindGroupDesc(sc, gpu.BindGroupDesc{
			Label:   label,
			Layout:  layout,
			Entries: entries,
		})
	})
	if err != nil {
		disposeScope(sc)
		return nil, err
	}
	if staleIdx >= 0 {
		replaced := p.bgCache[staleIdx]
		p.bgCache[staleIdx] = taaBGEntry{key: key, group: bg, scope: sc}
		p.retire(taaRetired{bg: replaced.group, scope: replaced.scope})
		return bg, nil
	}
	if len(p.bgCache) >= taaMaxCachedBGs {
		evicted := p.bgCache[0]
		copy(p.bgCache, p.bgCache[1:])
		p.bgCache[len(p.bgCache)-1] = taaBGEntry{key: key, group: bg, scope: sc}
		p.retire(taaRetired{bg: evicted.group, scope: evicted.scope})
		return bg, nil
	}
	p.bgCache = append(p.bgCache, taaBGEntry{key: key, group: bg, scope: sc})
	return bg, nil
}

func (p *TAAPass) retire(r taaRetired) {
	if r.buf == nil && r.rt == nil && r.bg == nil && r.scope == nil {
		return
	}
	p.retired = append(p.retired, r)
	if !p.frameStarted && len(p.retired) > taaMaxUnframedRet {
		drain := len(p.retired) / 2
		for i := range drain {
			_ = closeTAARetired(&p.retired[i])
			p.retired[i] = taaRetired{}
		}
		rem := copy(p.retired, p.retired[drain:])
		for i := rem; i < len(p.retired); i++ {
			p.retired[i] = taaRetired{}
		}
		p.retired = p.retired[:rem]
	}
}

func closeTAARetired(r *taaRetired) error {
	var err error
	if r.bg != nil {
		err = errors.Join(err, r.bg.Close())
	}
	if r.rt != nil {
		err = errors.Join(err, r.rt.Close())
	}
	if r.buf != nil {
		err = errors.Join(err, r.buf.Close())
	}
	disposeScope(r.scope)
	return err
}

func (p *TAAPass) drainRetired() error {
	var err error
	for i := range p.retired {
		err = errors.Join(err, closeTAARetired(&p.retired[i]))
		p.retired[i] = taaRetired{}
	}
	p.retired = p.retired[:0]
	return err
}

// Name implements [PostPass].
func (p *TAAPass) Name() string {
	if p == nil {
		return "taa"
	}
	return p.name
}

// Enabled implements [PostPass].
func (p *TAAPass) Enabled() bool {
	return p != nil && !p.closed && p.enabled
}

// SetEnabled implements [PostPass].
func (p *TAAPass) SetEnabled(enabled bool) {
	if p != nil {
		p.enabled = enabled
	}
}

// RequiredInputs implements [PostPass].
func (p *TAAPass) RequiredInputs() PostInputMask {
	return PostInputDepth | PostInputVelocity
}

// OutputColorSpace reports [PostColorSpaceInherit] for [PostComposer].
func (p *TAAPass) OutputColorSpace() PostColorSpace {
	return PostColorSpaceInherit
}

// BeginFrame resets the dynamic uniform ring cursor and drains deferred GPU retirements.
func (p *TAAPass) BeginFrame() {
	if p == nil || p.closed {
		return
	}
	p.frameStarted = true
	p.ringCursor = 0
	_ = p.drainRetired()
}

// ResetHistory invalidates accumulated temporal history so the next frame seeds history cleanly
// from the current frame (for example after a camera cut or scene teleport).
func (p *TAAPass) ResetHistory() {
	if p == nil {
		return
	}
	p.hasHistory = false
	p.hasCamera = false
	p.hasPrevCam = false
	p.hasView = false
	p.hasPrevView = false
	p.camApplied = false
}

// SetDevice updates the active device pointer after a retained device-loss restoration.
func (p *TAAPass) SetDevice(dev *gpu.Device) {
	if p != nil && dev != nil {
		p.dev = dev
	}
}

// Config returns the current normalized [TAAConfig].
func (p *TAAPass) Config() TAAConfig {
	if p == nil {
		return DefaultTAAConfig()
	}
	return p.cfg
}

// SetConfig validates and updates the TAA parameters.
func (p *TAAPass) SetConfig(cfg TAAConfig) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: taa pass is not valid", ErrInvalidPostProcess)
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	p.cfg = cfg.normalized()
	return nil
}

// ApplyJitter computes [HaltonJitter](frameIndex), applies it to cam via
// [scene3d.Camera.SetSubPixelJitter] using p's current dimensions, and returns (dx, dy).
func (p *TAAPass) ApplyJitter(cam *scene3d.Camera, frameIndex uint64) (dx, dy float32) {
	if p == nil || p.width == 0 || p.height == 0 {
		return 0, 0
	}
	dx, dy = HaltonJitter(frameIndex)
	if cam != nil {
		cam.SetSubPixelJitter(dx, dy, float32(p.width), float32(p.height))
	}
	p.jitterPx = math3d.Vec2{X: dx, Y: dy}
	return dx, dy
}

// ApplyCamera updates p's unjittered view-projection matrices (preserving Projection.Region),
// view matrix, reversed-Z mode, and region-scaled sub-pixel jitter from cam. Implements
// [PostComposer]'s optional camera hook.
func (p *TAAPass) ApplyCamera(cam *scene3d.Camera) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: taa pass is not valid", ErrInvalidPostProcess)
	}
	if cam == nil {
		return nil
	}
	proj, jitterNDC := unjitteredCameraProjection(cam)
	view := cam.ViewMatrix()
	vp := proj.Mul(view)
	invVP, ok := vp.Inverse()
	if !ok {
		return fmt.Errorf("%w: camera view-projection matrix is singular", ErrInvalidPostProcess)
	}
	_, _, ortho, revZ := postClipPlanes(proj)
	if p.hasCamera {
		p.prevViewProj = p.currViewProj
		p.hasPrevCam = true
	} else {
		p.prevViewProj = vp
		p.hasPrevCam = true
	}
	if p.hasView {
		p.prevView = p.currView
		p.hasPrevView = true
	} else {
		p.prevView = view
		p.hasPrevView = true
	}
	p.currViewProj = vp
	p.invViewProj = invVP
	p.currView = view
	p.reversedZ = revZ
	p.isOrtho = ortho
	p.hasCamera = true
	p.hasView = true
	p.camApplied = true

	// Recover region-scaled pixel jitter from NDC offset (+X right, +Y up in NDC).
	if p.width > 0 && p.height > 0 {
		p.jitterPx = math3d.Vec2{
			X: jitterNDC.X * float32(p.width) * 0.5,
			Y: -jitterNDC.Y * float32(p.height) * 0.5,
		}
	}
	return nil
}

// SetCameraMatrices explicitly sets unjittered camera matrices, jitter offset in pixels,
// and reversed-Z mode for depth reprojection and disocclusion detection.
func (p *TAAPass) SetCameraMatrices(currViewProj, prevViewProj, currView, prevView math3d.Mat4, jitterPx math3d.Vec2, reversedZ bool) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: taa pass is not valid", ErrInvalidPostProcess)
	}
	if !finiteMat4(currViewProj) || !finiteMat4(prevViewProj) {
		return fmt.Errorf("%w: taa camera matrix contains non-finite value", ErrInvalidPostProcess)
	}
	invVP, ok := currViewProj.Inverse()
	if !ok {
		return fmt.Errorf("%w: current view-projection matrix is singular", ErrInvalidPostProcess)
	}
	p.currViewProj = currViewProj
	p.prevViewProj = prevViewProj
	p.invViewProj = invVP
	p.currView = currView
	p.prevView = prevView
	p.jitterPx = jitterPx
	p.reversedZ = reversedZ
	p.isOrtho = currViewProj[3] == 0 && currViewProj[7] == 0 && currViewProj[11] == 0 && currViewProj[15] != 0
	p.hasCamera = true
	p.hasPrevCam = true
	p.hasView = currView != (math3d.Mat4{})
	p.hasPrevView = prevView != (math3d.Mat4{})
	p.camApplied = true
	return nil
}

// Width returns the pass width in pixels.
func (p *TAAPass) Width() uint32 {
	if p == nil {
		return 0
	}
	return p.width
}

// Height returns the pass height in pixels.
func (p *TAAPass) Height() uint32 {
	if p == nil {
		return 0
	}
	return p.height
}

// HistoryTexture returns the most recently written accumulated history texture, or nil when closed.
func (p *TAAPass) HistoryTexture() *gpu.Texture {
	if p == nil || p.closed || p.historyRT[p.historyIdx] == nil {
		return nil
	}
	return p.historyRT[p.historyIdx].Color
}

// Valid reports whether the pass is open and its GPU resources are live.
func (p *TAAPass) Valid() bool {
	return p != nil && !p.closed &&
		p.vb.Valid() && p.ringBuf.Valid() &&
		p.fallbackTex.Valid() && p.fallbackRT.Valid() &&
		p.historyRT[0].Valid() && p.historyRT[1].Valid() &&
		p.metaRT[0].Valid() && p.metaRT[1].Valid() &&
		p.resolvePipe.Valid()
}

// Resize transactionally reallocates ping-pong history and metadata render targets for width x height,
// resetting temporal history cleanly on dimension change.
func (p *TAAPass) Resize(dev *gpu.Device, width, height uint32) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: taa pass is not valid", ErrInvalidPostProcess)
	}
	if err := postValidateSize(width, height); err != nil {
		return err
	}
	if dev == nil {
		dev = p.dev
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if maxDim := dev.Limits().MaxTextureDimension2D; maxDim > 0 && (width > maxDim || height > maxDim) {
		return fmt.Errorf("%w: taa dimensions %dx%d exceed MaxTextureDimension2D %d", ErrInvalidPostProcess, width, height, maxDim)
	}
	if p.width == width && p.height == height && p.historyRT[0].Valid() && p.historyRT[1].Valid() {
		return nil
	}
	p.dev = dev
	return p.allocTargets(dev, width, height, true)
}

func (p *TAAPass) ensureFallbackDepthInit(rec RenderPassRecorder) {
	if p.fallbackDep == nil {
		return
	}
	ep := p.fallbackDep.Epoch()
	if p.fallbackDepInited && p.fallbackDepEpoch == ep {
		return
	}
	p.fbAtt[0] = gpu.ColorAttachment{
		Texture: p.fallbackRT.Color,
		LoadOp:  gpu.LoadClear,
		StoreOp: gpu.StoreStore,
	}
	p.fbDepthAtt = gpu.DepthStencilAttachment{
		Texture:      p.fallbackDep,
		DepthLoadOp:  gpu.LoadClear,
		DepthStoreOp: gpu.StoreStore,
		ClearDepth:   1.0,
	}
	pass := rec.BeginRenderPass(gpu.RenderPassDesc{
		Label:            p.fallbackClrLbl,
		ColorAttachments: p.fbAtt[:],
		DepthStencil:     &p.fbDepthAtt,
	})
	pass.End()
	p.fallbackDepInited = true
	p.fallbackDepEpoch = ep
}

// Apply runs TAA reading srcColor, optional depthTex, and optional velocityTex, writing
// the anti-aliased (and optionally CAS-sharpened) result to dstColor (nil writes to the swapchain).
func (p *TAAPass) Apply(dev *gpu.Device, rec RenderPassRecorder, srcColor, depthTex, velocityTex, dstColor *gpu.Texture) error {
	return p.ApplyWithReactive(dev, rec, srcColor, depthTex, velocityTex, nil, dstColor)
}

// ApplyWithReactive runs TAA with an additional optional reactive mask texture (.r in [0, 1])
// that rejects temporal history proportionally for particles or animated overlays.
func (p *TAAPass) ApplyWithReactive(dev *gpu.Device, rec RenderPassRecorder, srcColor, depthTex, velocityTex, reactiveTex, dstColor *gpu.Texture) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: taa pass is not valid", ErrInvalidPostProcess)
	}
	dstFmt := p.targetFormat
	if dstColor != nil {
		if !dstColor.Valid() {
			return fmt.Errorf("%w: invalid destination texture", ErrInvalidPostProcess)
		}
		dstFmt = dstColor.Desc().Format
	}
	return p.applyTo(dev, rec, srcColor, depthTex, velocityTex, reactiveTex, dstColor, dstFmt)
}

func (p *TAAPass) applyTo(dev *gpu.Device, rec RenderPassRecorder, srcColor, depthTex, velocityTex, reactiveTex, dstColor *gpu.Texture, dstFmt gpu.TextureFormat) error {
	pushDebugGroup(rec, "render3d.post.taa")
	defer popDebugGroup(rec)
	if p == nil || p.closed {
		return fmt.Errorf("%w: taa pass is not valid", ErrInvalidPostProcess)
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if !p.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: taa pass GPU resources are not valid"}
	}
	if rec == nil {
		return fmt.Errorf("%w: nil render pass recorder", ErrInvalidPostProcess)
	}
	if err := gtaoValidateColorTex("source color", srcColor, p.width, p.height, false); err != nil {
		return err
	}
	if depthTex != nil {
		if err := gtaoValidateDepthTex(depthTex, p.width, p.height); err != nil {
			return err
		}
	}
	if velocityTex != nil {
		if err := gtaoValidateColorTex("velocity", velocityTex, p.width, p.height, false); err != nil {
			return err
		}
		if velocityTex.Desc().Format.IsSRGB() {
			return fmt.Errorf("%w: velocity texture must not use sRGB format %s", ErrInvalidPostProcess, velocityTex.Desc().Format)
		}
	}
	if reactiveTex != nil {
		if err := gtaoValidateColorTex("reactive", reactiveTex, p.width, p.height, false); err != nil {
			return err
		}
	}
	if dstColor != nil {
		if err := gtaoValidateColorTex("destination", dstColor, p.width, p.height, true); err != nil {
			return err
		}
		if dstColor == srcColor || dstColor == velocityTex || dstColor == reactiveTex {
			return fmt.Errorf("%w: destination texture is also an input", ErrInvalidPostProcess)
		}
	}

	outPipe, err := p.outputPipelineFor(dev, dstFmt)
	if err != nil {
		return err
	}

	boundDepth := depthTex
	hasDepth := float32(1)
	if boundDepth == nil {
		p.ensureFallbackDepthInit(rec)
		boundDepth = p.fallbackDep
		hasDepth = 0
	}
	boundVel := velocityTex
	hasVel := float32(1)
	velEncodedU8 := float32(0)
	if boundVel == nil {
		boundVel = p.fallbackTex
		hasVel = 0
	} else if !boundVel.Desc().Format.IsFloat() {
		velEncodedU8 = 1
	}
	boundReact := reactiveTex
	hasReact := float32(1)
	if boundReact == nil {
		boundReact = p.fallbackTex
		hasReact = 0
	}

	readIdx := p.historyIdx
	writeIdx := 1 - readIdx
	histRead := p.historyRT[readIdx].Color
	metaRead := p.metaRT[readIdx].Color
	histWrite := p.historyRT[writeIdx].Color
	metaWrite := p.metaRT[writeIdx].Color
	if p.hasHistory && histRead.Epoch() != p.historyEpoch {
		p.hasHistory = false
	}

	// Pass 1: Temporal Resolve into historyRT[writeIdx] + metaRT[writeIdx].
	ringBuf, resOff, resSlot, err := p.allocRingSlot(dev)
	if err != nil {
		return err
	}

	var catmullFlag, hasHistFlag, revFlag, hasReprojFlag, hasPrevViewFlag, orthoFlag, metaU8Flag, disDisoccFlag float32
	if p.cfg.HistoryFilter == TAAFilterCatmullRom {
		catmullFlag = 1
	}
	if p.hasHistory {
		hasHistFlag = 1
	}
	if p.reversedZ {
		revFlag = 1
	}
	if p.hasCamera && p.hasPrevCam {
		hasReprojFlag = 1
	}
	if p.hasView && p.hasPrevView {
		hasPrevViewFlag = 1
	}
	if p.isOrtho {
		orthoFlag = 1
	}
	if !p.metaFormat.IsFloat() {
		metaU8Flag = 1
	}
	if p.cfg.DisableDisocclusion {
		disDisoccFlag = 1
	}

	invW := float32(1.0) / float32(p.width)
	invH := float32(1.0) / float32(p.height)
	postPutMat4(p.resolveBuf[:], 0, p.invViewProj)
	postPutMat4(p.resolveBuf[:], 64, p.prevViewProj)
	postPutMat4(p.resolveBuf[:], 128, p.currView)
	postPutMat4(p.resolveBuf[:], 192, p.prevView)
	postPutFloat32(p.resolveBuf[:], 256, invW)
	postPutFloat32(p.resolveBuf[:], 260, invH)
	postPutFloat32(p.resolveBuf[:], 264, float32(p.width))
	postPutFloat32(p.resolveBuf[:], 268, float32(p.height))
	postPutFloat32(p.resolveBuf[:], 272, p.cfg.BlendFactor)
	postPutFloat32(p.resolveBuf[:], 276, p.cfg.VarianceClipGamma)
	postPutFloat32(p.resolveBuf[:], 280, p.cfg.DisocclusionDepthThreshold)
	postPutFloat32(p.resolveBuf[:], 284, taaDefaultMaxAge)
	postPutFloat32(p.resolveBuf[:], 288, p.jitterPx.X*invW)
	postPutFloat32(p.resolveBuf[:], 292, p.jitterPx.Y*invH)
	postPutFloat32(p.resolveBuf[:], 296, catmullFlag)
	postPutFloat32(p.resolveBuf[:], 300, hasHistFlag)
	postPutFloat32(p.resolveBuf[:], 304, hasDepth)
	postPutFloat32(p.resolveBuf[:], 308, hasVel)
	postPutFloat32(p.resolveBuf[:], 312, velEncodedU8)
	postPutFloat32(p.resolveBuf[:], 316, hasReact)
	postPutFloat32(p.resolveBuf[:], 320, revFlag)
	postPutFloat32(p.resolveBuf[:], 324, hasReprojFlag)
	postPutFloat32(p.resolveBuf[:], 328, hasPrevViewFlag)
	postPutFloat32(p.resolveBuf[:], 332, orthoFlag)
	postPutFloat32(p.resolveBuf[:], 336, metaU8Flag)
	postPutFloat32(p.resolveBuf[:], 340, disDisoccFlag)
	postPutFloat32(p.resolveBuf[:], 344, 0)
	postPutFloat32(p.resolveBuf[:], 348, 0)
	p.writeRingSlot(dev, ringBuf, resOff, resSlot, p.resolveBuf[:])

	resKey := taaBGKey{
		tex0: srcColor, ep0: srcColor.Epoch(),
		tex1: histRead, ep1: histRead.Epoch(),
		tex2: metaRead, ep2: metaRead.Epoch(),
		tex3: boundDepth, ep3: boundDepth.Epoch(),
		tex4: boundVel, ep4: boundVel.Epoch(),
		tex5: boundReact, ep5: boundReact.Epoch(),
		buf: ringBuf, bufEp: ringBuf.Epoch(),
		kind: 1,
	}
	resBG, resStale := p.lookupBG(resKey)
	if resBG == nil {
		resBG, err = p.storeBG(dev, resKey, resStale, p.resolveBGLbl, p.resolveLayout, []gpu.BindGroupEntry{
			{Binding: 0, Buffer: ringBuf, Size: taaResolveUniformSize},
			{Binding: 1, Texture: srcColor},
			{Binding: 2, Texture: histRead},
			{Binding: 3, Texture: metaRead},
			{Binding: 4, Texture: boundDepth},
			{Binding: 5, Texture: boundVel},
			{Binding: 6, Texture: boundReact},
			{Binding: 7, Sampler: p.linearSamp},
			{Binding: 8, Sampler: p.nearestSamp},
		})
		if err != nil {
			return err
		}
	}

	p.mrtAtt[0] = gpu.ColorAttachment{
		Texture: histWrite,
		LoadOp:  gpu.LoadClear,
		StoreOp: gpu.StoreStore,
	}
	p.mrtAtt[1] = gpu.ColorAttachment{
		Texture: metaWrite,
		LoadOp:  gpu.LoadClear,
		StoreOp: gpu.StoreStore,
	}
	pass1 := rec.BeginRenderPass(gpu.RenderPassDesc{
		Label:            p.resolveLbl,
		ColorAttachments: p.mrtAtt[:],
	})
	pass1.SetPipeline(p.resolvePipe)
	p.dynOff[0] = resOff
	pass1.SetBindGroup(0, resBG, p.dynOff[:]...)
	pass1.SetVertexBuffer(0, p.vb, 0)
	pass1.Draw(3, 0)
	pass1.End()

	// Pass 2: Output + optional CAS sharpening -> dstColor (or swapchain).
	outRingBuf, outOff, outSlot, err := p.allocRingSlot(dev)
	if err != nil {
		return err
	}
	var srgbToLin float32
	srcFmt := srcColor.Desc().Format
	if !srcFmt.IsSRGB() && !srcFmt.IsFloat() && dstFmt.IsSRGB() {
		srgbToLin = 1
	}
	uvMinX := 0.5 * invW
	uvMinY := 0.5 * invH
	uvMaxX := max(uvMinX, 1.0-uvMinX)
	uvMaxY := max(uvMinY, 1.0-uvMinY)
	postPutFloat32(p.outputBuf[:], 0, invW)
	postPutFloat32(p.outputBuf[:], 4, invH)
	postPutFloat32(p.outputBuf[:], 8, p.cfg.Sharpness)
	postPutFloat32(p.outputBuf[:], 12, srgbToLin)
	postPutFloat32(p.outputBuf[:], 16, uvMinX)
	postPutFloat32(p.outputBuf[:], 20, uvMinY)
	postPutFloat32(p.outputBuf[:], 24, uvMaxX)
	postPutFloat32(p.outputBuf[:], 28, uvMaxY)
	p.writeRingSlot(dev, outRingBuf, outOff, outSlot, p.outputBuf[:])

	outKey := taaBGKey{
		tex0: histWrite, ep0: histWrite.Epoch(),
		buf: outRingBuf, bufEp: outRingBuf.Epoch(),
		kind: 2,
	}
	outBG, outStale := p.lookupBG(outKey)
	if outBG == nil {
		outBG, err = p.storeBG(dev, outKey, outStale, p.outputBGLbl, p.outputLayout, []gpu.BindGroupEntry{
			{Binding: 0, Buffer: outRingBuf, Size: taaOutputUniformSize},
			{Binding: 1, Texture: histWrite},
			{Binding: 2, Sampler: p.nearestSamp},
		})
		if err != nil {
			return err
		}
	}

	p.outAtt[0] = gpu.ColorAttachment{
		Texture: dstColor,
		LoadOp:  gpu.LoadClear,
		StoreOp: gpu.StoreStore,
	}
	pass2 := rec.BeginRenderPass(gpu.RenderPassDesc{
		Label:            p.outputLbl,
		ColorAttachments: p.outAtt[:],
	})
	pass2.SetPipeline(outPipe)
	p.dynOff[0] = outOff
	pass2.SetBindGroup(0, outBG, p.dynOff[:]...)
	pass2.SetVertexBuffer(0, p.vb, 0)
	pass2.Draw(3, 0)
	pass2.End()

	p.historyIdx = writeIdx
	p.hasHistory = true
	p.historyEpoch = histWrite.Epoch()
	p.camApplied = false
	return nil
}

// Execute implements [PostPass] so [TAAPass] plugs directly into [PostComposer].
func (p *TAAPass) Execute(rec RenderPassRecorder, ctx *PostContext) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: taa pass is not valid", ErrInvalidPostProcess)
	}
	if err := postCheckExecArgs(rec, ctx); err != nil {
		return err
	}
	if ctx.Width > 0 && ctx.Height > 0 && (ctx.Width != p.width || ctx.Height != p.height) {
		if err := p.Resize(ctx.Device, ctx.Width, ctx.Height); err != nil {
			return err
		}
	}
	// If ApplyCamera was not called for this frame, pull unjittered projection and jitter from PostContext.Camera.
	if !p.camApplied && ctx.Camera.View != (math3d.Mat4{}) {
		proj := ctx.Camera.UnjitteredProj
		if proj == (math3d.Mat4{}) {
			proj = ctx.Camera.Proj
		}
		if proj != (math3d.Mat4{}) {
			vp := proj.Mul(ctx.Camera.View)
			if invVP, ok := vp.Inverse(); ok {
				if p.hasCamera {
					p.prevViewProj = p.currViewProj
				} else {
					p.prevViewProj = vp
				}
				if p.hasView {
					p.prevView = p.currView
				} else {
					p.prevView = ctx.Camera.View
				}
				p.currViewProj = vp
				p.invViewProj = invVP
				p.currView = ctx.Camera.View
				p.reversedZ = ctx.Camera.ReversedZ
				p.isOrtho = ctx.Camera.Ortho
				if p.width > 0 && p.height > 0 {
					p.jitterPx = math3d.Vec2{
						X: ctx.Camera.JitterNDC.X * float32(p.width) * 0.5,
						Y: -ctx.Camera.JitterNDC.Y * float32(p.height) * 0.5,
					}
				}
				p.hasCamera = true
				p.hasPrevCam = true
				p.hasView = true
				p.hasPrevView = true
			}
		}
	}
	dstFmt := ctx.OutputFormat
	if dstFmt == gpu.FormatUndefined {
		if ctx.DstColor != nil {
			dstFmt = ctx.DstColor.Desc().Format
		} else {
			dstFmt = p.targetFormat
		}
	}
	return p.applyTo(ctx.Device, rec, ctx.SrcColor, ctx.Depth, ctx.Velocity, nil, ctx.DstColor, dstFmt)
}

// Close releases all GPU resources owned by p. Safe to call on nil or more than once.
func (p *TAAPass) Close() error {
	if p == nil || p.closed {
		return nil
	}
	p.closed = true
	var err error
	err = errors.Join(err, p.drainRetired())
	for i := range p.bgCache {
		if p.bgCache[i].group != nil {
			err = errors.Join(err, p.bgCache[i].group.Close())
		}
		disposeScope(p.bgCache[i].scope)
		p.bgCache[i] = taaBGEntry{}
	}
	p.bgCache = nil
	for i := range p.outputPipes {
		untrackGPUResource(p.outputPipes[i].trackID)
		if p.outputPipes[i].pipe != nil {
			err = errors.Join(err, p.outputPipes[i].pipe.Close())
		}
	}
	p.outputPipes = nil
	p.targetTrack.release()
	p.baseTrk.release()
	untrackGPUResource(p.ringTrackID)
	p.ringTrackID = 0
	err = errors.Join(err, postCloseAll(
		p.historyRT[0], p.historyRT[1],
		p.metaRT[0], p.metaRT[1],
		p.ringBuf,
		p.resolvePipe,
		p.resolveLayout, p.outputLayout,
		p.fallbackRT, p.fallbackTex,
		p.linearSamp, p.nearestSamp, p.vb,
	))
	p.historyRT = [2]*gpu.RenderTarget{}
	p.metaRT = [2]*gpu.RenderTarget{}
	p.ringBuf = nil
	p.resolvePipe = nil
	p.resolveLayout = nil
	p.outputLayout = nil
	p.fallbackRT = nil
	p.fallbackDep = nil
	p.fallbackTex = nil
	p.linearSamp = nil
	p.nearestSamp = nil
	p.vb = nil
	disposeScope(p.targetScope)
	p.targetScope = nil
	disposeScope(p.ringScope)
	p.ringScope = nil
	disposeScope(p.baseScope)
	p.baseScope = nil
	return err
}
