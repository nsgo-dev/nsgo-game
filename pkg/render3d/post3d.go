package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ErrInvalidPostProcess is wrapped by every validation error returned by 3D post-processing configurations and constructors ([BloomConfig.Validate], [SSAOConfig.Validate], [SSRConfig.Validate], [DepthOfFieldConfig.Validate], [AnimePostConfig.Validate], [NewBloomPass], [NewSSAOPass], [NewSSRPass], [NewDepthOfFieldPass], [NewAnimePostPass], [NewAnimeGBufferTarget], and [NewPostStack3D]).
var ErrInvalidPostProcess = errors.New("render3d: invalid post-processing configuration")

const (
	postMaxBloomBlurPasses = 8
	postMaxSSAOSamples     = 16
	postMinSSAOSamples     = 4
	postMaxSSAOBlurRadius  = 4
	postDoFTapCount        = 18

	postBloomExtractUniformSize   = 16
	postBloomBlurUniformSize      = 16
	postBloomCompositeUniformSize = 16
	postSSAOUniformSize           = 64 + 64 + 16 + 16 + postMaxSSAOSamples*16 // 416 bytes
	postSSAOBlurUniformSize       = 64 + 16                                   // 80 bytes
	postSSAOCompUniformSize       = 64 + 16 + 16                              // 96 bytes
	postDoFCoCUniformSize         = 32
	postDoFBokehUniformSize       = 16 + postDoFTapCount*16 // 304 bytes
)

// postDoFLensCap caps a thin-lens blur radius at this multiple of DepthOfFieldConfig.LensBlur, its value at infinity. It is 1 so the whole background maps onto CoC 0..1, the range the gather's two tap rings and their smoothstep thresholds are tuned for; a larger cap would leave the outer ring unused behind the focus. fs_dof_coc's thin-lens branch divides by it.
const postDoFLensCap = 1

// Shared fullscreen triangle vertex stage prepended to every post-processing WGSL module. Z is 0.0 (never 1.0) so fullscreen triangles never clip at the far depth plane.
const postFullscreenVertexWGSL = `
struct PostVertexIn {
	@location(0) pos: vec2<f32>,
	@location(1) uv: vec2<f32>,
}

struct PostVertexOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_post(in: PostVertexIn) -> PostVertexOut {
	var out: PostVertexOut;
	out.pos = vec4<f32>(in.pos, 0.0, 1.0);
	out.uv = in.uv;
	return out;
}
`

const postBlitWGSL = postFullscreenVertexWGSL + `
@group(0) @binding(0) var src_tex: texture_2d<f32>;
@group(0) @binding(1) var src_samp: sampler;

@fragment
fn fs_blit(in: PostVertexOut) -> @location(0) vec4<f32> {
	return textureSampleLevel(src_tex, src_samp, in.uv, 0.0);
}
`

const postBloomExtractWGSL = postFullscreenVertexWGSL + `
struct BloomExtractUniform {
	params: vec4<f32>, // x=threshold, y=soft_knee, z=use_mask (0 or 1), w=0
}

@group(0) @binding(0) var<uniform> u: BloomExtractUniform;
@group(0) @binding(1) var src_tex: texture_2d<f32>;
@group(0) @binding(2) var mask_tex: texture_2d<f32>;
@group(0) @binding(3) var src_samp: sampler;

fn extract_scrub(c: vec3<f32>) -> vec3<f32> {
	let r = select(0.0, c.r, c.r >= 0.0 && c.r < 1e20);
	let g = select(0.0, c.g, c.g >= 0.0 && c.g < 1e20);
	let b = select(0.0, c.b, c.b >= 0.0 && c.b < 1e20);
	return vec3<f32>(r, g, b);
}

@fragment
fn fs_bloom_extract(in: PostVertexOut) -> @location(0) vec4<f32> {
	let c = extract_scrub(textureSampleLevel(src_tex, src_samp, in.uv, 0.0).rgb);
	let threshold = u.params.x;
	let soft_knee = u.params.y;
	let br = max(c.r, max(c.g, c.b));
	let knee = threshold * soft_knee;
	var contrib: f32 = 0.0;
	if (knee > 0.0001) {
		let soft = clamp(br - threshold + knee, 0.0, 2.0 * knee);
		let soft_c = (soft * soft) / (4.0 * knee);
		contrib = max(soft_c, br - threshold) / max(br, 0.0001);
	} else if (br > threshold) {
		contrib = (br - threshold) / max(br, 0.0001);
	}
	var bright = c * max(contrib, 0.0);
	if (u.params.z > 0.5) {
		let m = extract_scrub(textureSampleLevel(mask_tex, src_samp, in.uv, 0.0).rgb);
		let mw = clamp(max(m.r, max(m.g, m.b)), 0.0, 1.0);
		bright = bright * mw;
	}
	return vec4<f32>(bright, 1.0);
}
`

// 9-tap separable Gaussian blur with precomputed weights (sum = 1.0, no exp/exp2 calls).
const postBloomBlurWGSL = postFullscreenVertexWGSL + `
struct BloomBlurUniform {
	step_dir: vec4<f32>, // x=dx, y=dy, z=0, w=0
}

@group(0) @binding(0) var<uniform> u: BloomBlurUniform;
@group(0) @binding(1) var src_tex: texture_2d<f32>;
@group(0) @binding(2) var src_samp: sampler;

@fragment
fn fs_bloom_blur(in: PostVertexOut) -> @location(0) vec4<f32> {
	let d = u.step_dir.xy;
	var sum = textureSampleLevel(src_tex, src_samp, in.uv, 0.0).rgb * 0.22702703;
	sum = sum + textureSampleLevel(src_tex, src_samp, in.uv + d * 1.0, 0.0).rgb * 0.19459459;
	sum = sum + textureSampleLevel(src_tex, src_samp, in.uv - d * 1.0, 0.0).rgb * 0.19459459;
	sum = sum + textureSampleLevel(src_tex, src_samp, in.uv + d * 2.0, 0.0).rgb * 0.12162162;
	sum = sum + textureSampleLevel(src_tex, src_samp, in.uv - d * 2.0, 0.0).rgb * 0.12162162;
	sum = sum + textureSampleLevel(src_tex, src_samp, in.uv + d * 3.0, 0.0).rgb * 0.05405405;
	sum = sum + textureSampleLevel(src_tex, src_samp, in.uv - d * 3.0, 0.0).rgb * 0.05405405;
	sum = sum + textureSampleLevel(src_tex, src_samp, in.uv + d * 4.0, 0.0).rgb * 0.01621622;
	sum = sum + textureSampleLevel(src_tex, src_samp, in.uv - d * 4.0, 0.0).rgb * 0.01621622;
	return vec4<f32>(sum, 1.0);
}
`

const postBloomCompositeWGSL = postFullscreenVertexWGSL + `
struct BloomCompositeUniform {
	params: vec4<f32>, // x=intensity, y=0, z=0, w=0
}

@group(0) @binding(0) var<uniform> u: BloomCompositeUniform;
@group(0) @binding(1) var scene_tex: texture_2d<f32>;
@group(0) @binding(2) var bloom_tex: texture_2d<f32>;
@group(0) @binding(3) var samp: sampler;

@fragment
fn fs_bloom_composite(in: PostVertexOut) -> @location(0) vec4<f32> {
	let base = textureSampleLevel(scene_tex, samp, in.uv, 0.0);
	let glow = textureSampleLevel(bloom_tex, samp, in.uv, 0.0).rgb;
	return vec4<f32>(base.rgb + glow * u.params.x, base.a);
}
`

const postSSAOWGSL = postFullscreenVertexWGSL + `
struct SSAOUniform {
	proj: mat4x4<f32>,
	inv_proj: mat4x4<f32>,
	params: vec4<f32>, // x=radius, y=bias, z=intensity, w=power
	screen: vec4<f32>, // x=1/w, y=1/h, z=sample_count, w=reversed_z (0 or 1)
	kernel: array<vec4<f32>, 16>,
}

@group(0) @binding(0) var<uniform> u: SSAOUniform;
@group(0) @binding(1) var depth_tex: texture_depth_2d;
@group(0) @binding(2) var depth_samp: sampler;

fn ssao_view_pos(uv: vec2<f32>, d: f32) -> vec3<f32> {
	let ndc = vec4<f32>(uv.x * 2.0 - 1.0, 1.0 - uv.y * 2.0, d, 1.0);
	let vh = u.inv_proj * ndc;
	var w = vh.w;
	if (abs(w) < 1e-6) {
		w = 1.0;
	}
	return vh.xyz / w;
}

@fragment
fn fs_ssao(in: PostVertexOut) -> @location(0) vec4<f32> {
	let is_rev = u.screen.w > 0.5;
	let dC = textureSampleLevel(depth_tex, depth_samp, in.uv, 0);
	if (select(dC >= 0.9999, dC <= 1e-7, is_rev)) {
		return vec4<f32>(1.0, 1.0, 1.0, 1.0);
	}
	let intensity = u.params.z;
	if (intensity <= 0.0) {
		return vec4<f32>(1.0, 1.0, 1.0, 1.0);
	}

	let tx = u.screen.x;
	let ty = u.screen.y;
	let pC = ssao_view_pos(in.uv, dC);

	let uvR = vec2<f32>(min(in.uv.x + tx, 1.0), in.uv.y);
	let uvL = vec2<f32>(max(in.uv.x - tx, 0.0), in.uv.y);
	let uvU = vec2<f32>(in.uv.x, max(in.uv.y - ty, 0.0));
	let uvD = vec2<f32>(in.uv.x, min(in.uv.y + ty, 1.0));

	let pR = ssao_view_pos(uvR, textureSampleLevel(depth_tex, depth_samp, uvR, 0));
	let pL = ssao_view_pos(uvL, textureSampleLevel(depth_tex, depth_samp, uvL, 0));
	let pU = ssao_view_pos(uvU, textureSampleLevel(depth_tex, depth_samp, uvU, 0));
	let pD = ssao_view_pos(uvD, textureSampleLevel(depth_tex, depth_samp, uvD, 0));

	var dx = pR - pC;
	if (abs(pC.z - pL.z) < abs(pR.z - pC.z)) {
		dx = pC - pL;
	}
	var dy = pU - pC;
	if (abs(pC.z - pD.z) < abs(pU.z - pC.z)) {
		dy = pC - pD;
	}
	let cross_n = cross(dx, dy);
	var n = vec3<f32>(0.0, 0.0, 1.0);
	if (dot(cross_n, cross_n) > 1e-12) {
		n = normalize(cross_n);
	}

	// Deterministic 4x4 stratified rotation angle in [0, 2*pi).
	let ix = floor(in.pos.x);
	let iy = floor(in.pos.y);
	let cx = ix - floor(ix * 0.25) * 4.0;
	let cy = iy - floor(iy * 0.25) * 4.0;
	let cell = cy * 4.0 + cx;
	let ridx = cell * 7.0 - floor(cell * 7.0 * 0.0625) * 16.0;
	let ang = ridx * 0.39269908;
	var rvec = vec3<f32>(cos(ang), sin(ang), 0.0);
	if (abs(dot(rvec, n)) > 0.95) {
		rvec = vec3<f32>(0.0, 0.0, 1.0);
		if (abs(dot(rvec, n)) > 0.95) {
			rvec = vec3<f32>(1.0, 0.0, 0.0);
		}
	}
	let tangent = normalize(rvec - n * dot(rvec, n));
	let bitangent = cross(n, tangent);

	let radius = u.params.x;
	let bias = u.params.y;
	let power = u.params.w;
	let count = i32(u.screen.z + 0.5);

	var occlusion: f32 = 0.0;
	for (var i: i32 = 0; i < 16; i = i + 1) {
		if (i >= count) {
			break;
		}
		let k = u.kernel[i].xyz;
		let offset = tangent * k.x + bitangent * k.y + n * k.z;
		let spos = pC + offset * radius;

		let clip = u.proj * vec4<f32>(spos, 1.0);
		if (clip.w <= 0.0001) {
			continue;
		}
		let ndc = clip.xyz / clip.w;
		let suv = vec2<f32>(ndc.x * 0.5 + 0.5, 0.5 - ndc.y * 0.5);
		if (suv.x < 0.0 || suv.x > 1.0 || suv.y < 0.0 || suv.y > 1.0) {
			continue;
		}
		let occ_d = textureSampleLevel(depth_tex, depth_samp, suv, 0);
		if (select(occ_d >= 0.9999, occ_d <= 1e-7, is_rev)) {
			continue;
		}
		let occ_pos = ssao_view_pos(suv, occ_d);
		let dz = abs(pC.z - occ_pos.z);
		let range_check = 1.0 - smoothstep(radius * 0.5, radius * 1.5, dz);
		if (occ_pos.z >= spos.z + bias) {
			occlusion = occlusion + range_check;
		}
	}

	let raw_ao = 1.0 - clamp((occlusion / max(u.screen.z, 1.0)) * intensity, 0.0, 1.0);
	var ao = 1.0;
	if (raw_ao < 0.9999) {
		ao = pow(max(raw_ao, 0.0001), power);
	}
	return vec4<f32>(ao, ao, ao, 1.0);
}
`

const postSSAOBlurWGSL = postFullscreenVertexWGSL + `
struct SSAOBlurUniform {
	inv_proj: mat4x4<f32>,
	params: vec4<f32>, // x=1/w, y=1/h, z=blur_radius, w=depth_threshold
}

@group(0) @binding(0) var<uniform> u: SSAOBlurUniform;
@group(0) @binding(1) var ao_tex: texture_2d<f32>;
@group(0) @binding(2) var depth_tex: texture_depth_2d;
@group(0) @binding(3) var samp: sampler;

fn blur_view_z(uv: vec2<f32>, d: f32) -> f32 {
	let ndc = vec4<f32>(uv.x * 2.0 - 1.0, 1.0 - uv.y * 2.0, d, 1.0);
	let vh = u.inv_proj * ndc;
	var w = vh.w;
	if (abs(w) < 1e-6) {
		w = 1.0;
	}
	return vh.z / w;
}

@fragment
fn fs_ssao_blur(in: PostVertexOut) -> @location(0) vec4<f32> {
	let center_ao = textureSampleLevel(ao_tex, samp, in.uv, 0.0).r;
	let r = i32(u.params.z + 0.5);
	if (r <= 0) {
		return vec4<f32>(center_ao, center_ao, center_ao, 1.0);
	}
	let is_rev = (u.inv_proj[2][3] > 0.0) || (u.inv_proj[2][3] == 0.0 && u.inv_proj[2][2] > 0.0);
	let center_d = textureSampleLevel(depth_tex, samp, in.uv, 0);
	if (select(center_d >= 0.9999, center_d <= 1e-7, is_rev)) {
		return vec4<f32>(1.0, 1.0, 1.0, 1.0);
	}
	let center_z = blur_view_z(in.uv, center_d);
	let thresh = max(u.params.w, 0.0001);
	let inv_r2 = 1.0 / f32(r * r + 1);

	var acc: f32 = 0.0;
	var wsum: f32 = 0.0;
	for (var dy: i32 = -r; dy <= r; dy = dy + 1) {
		for (var dx: i32 = -r; dx <= r; dx = dx + 1) {
			let suv = clamp(in.uv + vec2<f32>(f32(dx) * u.params.x, f32(dy) * u.params.y), vec2<f32>(0.0), vec2<f32>(1.0));
			let sd = textureSampleLevel(depth_tex, samp, suv, 0);
			if (select(sd >= 0.9999, sd <= 1e-7, is_rev)) {
				continue;
			}
			let sz = blur_view_z(suv, sd);
			let dz = abs(center_z - sz) / thresh;
			let depth_w = 1.0 / (1.0 + dz * dz);
			let dist2 = f32(dx * dx + dy * dy);
			let spatial_w = 1.0 / (1.0 + dist2 * inv_r2);
			let w = depth_w * spatial_w;
			let sao = textureSampleLevel(ao_tex, samp, suv, 0.0).r;
			acc = acc + sao * w;
			wsum = wsum + w;
		}
	}
	let out_ao = acc / max(wsum, 0.0001);
	return vec4<f32>(out_ao, out_ao, out_ao, 1.0);
}
`

const postSSAOCompositeWGSL = postFullscreenVertexWGSL + `
struct SSAOCompUniform {
	inv_proj: mat4x4<f32>,
	params: vec4<f32>, // x=ao_w, y=ao_h, z=depth_threshold, w=half_res (0 or 1)
	flags: vec4<f32>,  // x=reversed_z (0 or 1), y=0, z=0, w=0
}

@group(0) @binding(0) var<uniform> u: SSAOCompUniform;
@group(0) @binding(1) var scene_tex: texture_2d<f32>;
@group(0) @binding(2) var ao_tex: texture_2d<f32>;
@group(0) @binding(3) var depth_tex: texture_depth_2d;
@group(0) @binding(4) var color_samp: sampler;
@group(0) @binding(5) var depth_samp: sampler;

fn ssao_comp_view_z(uv: vec2<f32>, d: f32) -> f32 {
	let ndc = vec4<f32>(uv.x * 2.0 - 1.0, 1.0 - uv.y * 2.0, d, 1.0);
	let vh = u.inv_proj * ndc;
	var w = vh.w;
	if (abs(w) < 1e-6) {
		w = 1.0;
	}
	return vh.z / w;
}

@fragment
fn fs_ssao_composite(in: PostVertexOut) -> @location(0) vec4<f32> {
	let scene = textureSampleLevel(scene_tex, color_samp, in.uv, 0.0);
	if (u.params.w < 0.5) {
		let ao = textureSampleLevel(ao_tex, color_samp, in.uv, 0.0).r;
		return vec4<f32>(scene.rgb * ao, scene.a);
	}

	let is_rev = u.flags.x > 0.5;
	let dC = textureSampleLevel(depth_tex, depth_samp, in.uv, 0);
	if (select(dC >= 0.999999, dC <= 1e-6, is_rev)) {
		return scene;
	}
	let zC = ssao_comp_view_z(in.uv, dC);
	let ao_size = max(u.params.xy, vec2<f32>(1.0, 1.0));
	let inv_ao = vec2<f32>(1.0 / ao_size.x, 1.0 / ao_size.y);
	let uv_min = inv_ao * 0.5;
	let uv_max = vec2<f32>(1.0, 1.0) - uv_min;
	let thresh = max(u.params.z, 0.001);

	let f = in.uv * ao_size - vec2<f32>(0.5, 0.5);
	let base = floor(f);
	let frac = clamp(f - base, vec2<f32>(0.0, 0.0), vec2<f32>(1.0, 1.0));

	let uv00 = clamp((base + vec2<f32>(0.5, 0.5)) * inv_ao, uv_min, uv_max);
	let uv10 = clamp((base + vec2<f32>(1.5, 0.5)) * inv_ao, uv_min, uv_max);
	let uv01 = clamp((base + vec2<f32>(0.5, 1.5)) * inv_ao, uv_min, uv_max);
	let uv11 = clamp((base + vec2<f32>(1.5, 1.5)) * inv_ao, uv_min, uv_max);

	let bw00 = (1.0 - frac.x) * (1.0 - frac.y);
	let bw10 = frac.x * (1.0 - frac.y);
	let bw01 = (1.0 - frac.x) * frac.y;
	let bw11 = frac.x * frac.y;

	var acc: f32 = 0.0;
	var wsum: f32 = 0.0;
	var best_dz: f32 = 1e20;
	var best_ao: f32 = 1.0;

	// Tap 00
	let d00 = textureSampleLevel(depth_tex, depth_samp, uv00, 0);
	if (!select(d00 >= 0.999999, d00 <= 1e-6, is_rev)) {
		let ao00 = textureSampleLevel(ao_tex, depth_samp, uv00, 0.0).r;
		let dz00 = abs(zC - ssao_comp_view_z(uv00, d00));
		if (dz00 < best_dz) {
			best_dz = dz00;
			best_ao = ao00;
		}
		let ndz = dz00 / thresh;
		if (ndz <= 2.5) {
			let w = bw00 / (1.0 + 16.0 * ndz * ndz);
			acc = acc + ao00 * w;
			wsum = wsum + w;
		}
	}
	// Tap 10
	let d10 = textureSampleLevel(depth_tex, depth_samp, uv10, 0);
	if (!select(d10 >= 0.999999, d10 <= 1e-6, is_rev)) {
		let ao10 = textureSampleLevel(ao_tex, depth_samp, uv10, 0.0).r;
		let dz10 = abs(zC - ssao_comp_view_z(uv10, d10));
		if (dz10 < best_dz) {
			best_dz = dz10;
			best_ao = ao10;
		}
		let ndz = dz10 / thresh;
		if (ndz <= 2.5) {
			let w = bw10 / (1.0 + 16.0 * ndz * ndz);
			acc = acc + ao10 * w;
			wsum = wsum + w;
		}
	}
	// Tap 01
	let d01 = textureSampleLevel(depth_tex, depth_samp, uv01, 0);
	if (!select(d01 >= 0.999999, d01 <= 1e-6, is_rev)) {
		let ao01 = textureSampleLevel(ao_tex, depth_samp, uv01, 0.0).r;
		let dz01 = abs(zC - ssao_comp_view_z(uv01, d01));
		if (dz01 < best_dz) {
			best_dz = dz01;
			best_ao = ao01;
		}
		let ndz = dz01 / thresh;
		if (ndz <= 2.5) {
			let w = bw01 / (1.0 + 16.0 * ndz * ndz);
			acc = acc + ao01 * w;
			wsum = wsum + w;
		}
	}
	// Tap 11
	let d11 = textureSampleLevel(depth_tex, depth_samp, uv11, 0);
	if (!select(d11 >= 0.999999, d11 <= 1e-6, is_rev)) {
		let ao11 = textureSampleLevel(ao_tex, depth_samp, uv11, 0.0).r;
		let dz11 = abs(zC - ssao_comp_view_z(uv11, d11));
		if (dz11 < best_dz) {
			best_dz = dz11;
			best_ao = ao11;
		}
		let ndz = dz11 / thresh;
		if (ndz <= 2.5) {
			let w = bw11 / (1.0 + 16.0 * ndz * ndz);
			acc = acc + ao11 * w;
			wsum = wsum + w;
		}
	}

	var ao = best_ao;
	if (wsum > 1e-4) {
		ao = acc / wsum;
	}
	return vec4<f32>(scene.rgb * ao, scene.a);
}
`

const postDoFCoCWGSL = postFullscreenVertexWGSL + `
struct DoFCoCUniform {
	params: vec4<f32>, // x=focus_distance, y=focus_range, z=near, w=far
	flags: vec4<f32>,  // x=ortho (0 or 1), y=reversed_z (0 or 1), z=thin lens (0 or 1), w=0
}

@group(0) @binding(0) var<uniform> u: DoFCoCUniform;
@group(0) @binding(1) var scene_tex: texture_2d<f32>;
@group(0) @binding(2) var depth_tex: texture_depth_2d;
@group(0) @binding(3) var color_samp: sampler;
@group(0) @binding(4) var depth_samp: sampler;

@fragment
fn fs_dof_coc(in: PostVertexOut) -> @location(0) vec4<f32> {
	let scene = textureSampleLevel(scene_tex, color_samp, in.uv, 0.0);
	let d = textureSampleLevel(depth_tex, depth_samp, in.uv, 0);
	let is_rev = u.flags.y > 0.5;
	let near = u.params.z;
	let far = u.params.w;
	var lin_d: f32 = far;
	if (u.flags.x > 0.5) {
		lin_d = select(near + d * (far - near), far - d * (far - near), is_rev);
	} else {
		let denom = select(far - d * (far - near), near + d * (far - near), is_rev);
		lin_d = (near * far) / max(denom, 0.0001);
	}
	var signed_coc = clamp((lin_d - u.params.x) / max(u.params.y, 0.0001), -1.0, 1.0);
	if (u.flags.z > 0.5) {
		// Thin lens: the radius is lens_blur * |d - focus| / d, normalized by the bokeh radius of postDoFLensCap (1) * lens_blur.
		signed_coc = clamp((lin_d - u.params.x) / max(lin_d, 0.0001), -1.0, 1.0);
	}
	let enc_coc = signed_coc * 0.5 + 0.5;
	return vec4<f32>(scene.rgb, enc_coc);
}
`

const postDoFBokehWGSL = postFullscreenVertexWGSL + `
struct DoFBokehUniform {
	params: vec4<f32>, // x=1/w, y=1/h, z=max_blur_radius, w=0
	taps: array<vec4<f32>, 18>, // x=dx, y=dy, z=ring_radius, w=0
}

@group(0) @binding(0) var<uniform> u: DoFBokehUniform;
@group(0) @binding(1) var scene_tex: texture_2d<f32>;
@group(0) @binding(2) var coc_tex: texture_2d<f32>;
@group(0) @binding(3) var samp: sampler;

@fragment
fn fs_dof_bokeh(in: PostVertexOut) -> @location(0) vec4<f32> {
	let base = textureSampleLevel(scene_tex, samp, in.uv, 0.0);
	let max_radius = u.params.z;
	if (max_radius <= 0.0001) {
		return base;
	}
	let center_coc_sample = textureSampleLevel(coc_tex, samp, in.uv, 0.0);
	let center_signed = center_coc_sample.a * 2.0 - 1.0;
	let center_coc = abs(center_signed);
	let texel = u.params.xy;

	var acc_rgb = base.rgb;
	var acc_w: f32 = 1.0;

	for (var i: i32 = 0; i < 18; i = i + 1) {
		let tap_info = u.taps[i];
		let r = tap_info.z;
		let suv = clamp(in.uv + tap_info.xy * max_radius * texel, vec2<f32>(0.0), vec2<f32>(1.0));
		let tap = textureSampleLevel(coc_tex, samp, suv, 0.0);
		let tap_signed = tap.a * 2.0 - 1.0;
		let tap_coc = abs(tap_signed);
		var eff_coc: f32 = min(tap_coc, center_coc);
		if (tap_signed < 0.0) {
			eff_coc = tap_coc;
		}
		let w = smoothstep(r - 0.25, r + 0.1, eff_coc);
		acc_rgb = acc_rgb + tap.rgb * w;
		acc_w = acc_w + w;
	}

	return vec4<f32>(acc_rgb / acc_w, base.a);
}
`

var staticWGSLCache sync.Map // map[string]*gpu.ShaderModule

// compileCachedWGSL compiles a static built-in WGSL shader module once per process and reuses the portable ShaderModule across pipelines and devices.
func compileCachedWGSL(src string) (*gpu.ShaderModule, error) {
	if cached, ok := staticWGSLCache.Load(src); ok {
		return cached.(*gpu.ShaderModule), nil
	}
	mod, err := gpu.CompileWGSL(src)
	if err != nil {
		return nil, err
	}
	actual, _ := staticWGSLCache.LoadOrStore(src, mod)
	return actual.(*gpu.ShaderModule), nil
}

type postShaderCache struct {
	blitOnce       sync.Once
	blitErr        error
	blit           *gpu.ShaderModule
	bloomOnce      sync.Once
	bloomErr       error
	bloomExtract   *gpu.ShaderModule
	bloomBlur      *gpu.ShaderModule
	bloomComposite *gpu.ShaderModule
	ssaoOnce       sync.Once
	ssaoErr        error
	ssao           *gpu.ShaderModule
	ssaoBlur       *gpu.ShaderModule
	ssaoComposite  *gpu.ShaderModule
	dofOnce        sync.Once
	dofErr         error
	dofCoC         *gpu.ShaderModule
	dofBokeh       *gpu.ShaderModule
}

var postShaders postShaderCache

func compilePostShader(label, src string, errDst *error) *gpu.ShaderModule {
	if *errDst != nil {
		return nil
	}
	m, err := gpu.CompileShader(gpu.ShaderDesc{Label: label, Source: src})
	if err != nil {
		*errDst = fmt.Errorf("render3d: compile %s shader: %w", label, err)
		return nil
	}
	return m
}

func getPostBlitShaders() (*postShaderCache, error) {
	postShaders.blitOnce.Do(func() {
		postShaders.blit = compilePostShader("render3d.post.blit", postBlitWGSL, &postShaders.blitErr)
	})
	if postShaders.blitErr != nil {
		return nil, postShaders.blitErr
	}
	return &postShaders, nil
}

func getPostBloomShaders() (*postShaderCache, error) {
	postShaders.bloomOnce.Do(func() {
		postShaders.bloomExtract = compilePostShader("render3d.post.bloom.extract", postBloomExtractWGSL, &postShaders.bloomErr)
		postShaders.bloomBlur = compilePostShader("render3d.post.bloom.blur", postBloomBlurWGSL, &postShaders.bloomErr)
		postShaders.bloomComposite = compilePostShader("render3d.post.bloom.composite", postBloomCompositeWGSL, &postShaders.bloomErr)
	})
	if postShaders.bloomErr != nil {
		return nil, postShaders.bloomErr
	}
	return &postShaders, nil
}

func getPostSSAOShaders() (*postShaderCache, error) {
	postShaders.ssaoOnce.Do(func() {
		postShaders.ssao = compilePostShader("render3d.post.ssao", postSSAOWGSL, &postShaders.ssaoErr)
		postShaders.ssaoBlur = compilePostShader("render3d.post.ssao.blur", postSSAOBlurWGSL, &postShaders.ssaoErr)
		postShaders.ssaoComposite = compilePostShader("render3d.post.ssao.composite", postSSAOCompositeWGSL, &postShaders.ssaoErr)
	})
	if postShaders.ssaoErr != nil {
		return nil, postShaders.ssaoErr
	}
	return &postShaders, nil
}

func getPostDoFShaders() (*postShaderCache, error) {
	postShaders.dofOnce.Do(func() {
		postShaders.dofCoC = compilePostShader("render3d.post.dof.coc", postDoFCoCWGSL, &postShaders.dofErr)
		postShaders.dofBokeh = compilePostShader("render3d.post.dof.bokeh", postDoFBokehWGSL, &postShaders.dofErr)
	})
	if postShaders.dofErr != nil {
		return nil, postShaders.dofErr
	}
	return &postShaders, nil
}

func postFullscreenVertexLayout() gpu.VertexBufferLayout {
	return gpu.VertexBufferLayout{
		Stride: 4 * 4,
		Attributes: []gpu.VertexAttribute{
			{Location: 0, Offset: 0, Format: gpu.VertexFloat32x2},
			{Location: 1, Offset: 2 * 4, Format: gpu.VertexFloat32x2},
		},
	}
}

func createPostFullscreenVB(cx *core.Scope, dev *gpu.Device, retained bool) (*gpu.Buffer, error) {
	verts := [12]float32{
		-1, -1, 0, 1,
		3, -1, 2, 1,
		-1, 3, 0, -1,
	}
	var data [48]byte
	for i, f := range verts {
		binary.LittleEndian.PutUint32(data[i*4:], math.Float32bits(f))
	}
	return dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    "render3d.post.fullscreen",
		Size:     uint64(len(data)),
		Usage:    gpu.UsageVertex,
		Data:     data[:],
		Retained: retained,
	})
}

func createPostPipeline(
	cx *core.Scope,
	dev *gpu.Device,
	label string,
	mod *gpu.ShaderModule,
	fragEntry string,
	layout *gpu.BindGroupLayout,
	targetFormat gpu.TextureFormat,
) (*gpu.Pipeline, error) {
	return createPostPipelineRetained(cx, dev, label, mod, fragEntry, layout, targetFormat, false)
}

func createPostPipelineRetained(
	cx *core.Scope,
	dev *gpu.Device,
	label string,
	mod *gpu.ShaderModule,
	fragEntry string,
	layout *gpu.BindGroupLayout,
	targetFormat gpu.TextureFormat,
	retained bool,
) (*gpu.Pipeline, error) {
	return dev.CreatePipeline(cx, gpu.PipelineDesc{
		Label:         label,
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_post"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: fragEntry},
		Layouts:       []*gpu.BindGroupLayout{layout},
		VertexBuffers: []gpu.VertexBufferLayout{postFullscreenVertexLayout()},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, CullMode: gpu.CullNone},
		Targets:       []gpu.ColorTargetState{{Format: targetFormat, WriteMask: gpu.ColorWriteAll}},
		Retained:      retained,
	})
}

func drawPostFullscreen(rec RenderPassRecorder, label string, dst *gpu.Texture, pipe *gpu.Pipeline, bg *gpu.BindGroup, vb *gpu.Buffer) {
	var att [1]gpu.ColorAttachment
	drawPostFullscreenScratch(rec, label, dst, pipe, bg, vb, &att)
}

func drawPostFullscreenScratch(rec RenderPassRecorder, label string, dst *gpu.Texture, pipe *gpu.Pipeline, bg *gpu.BindGroup, vb *gpu.Buffer, att *[1]gpu.ColorAttachment) {
	att[0] = gpu.ColorAttachment{
		Texture: dst,
		LoadOp:  gpu.LoadClear,
		StoreOp: gpu.StoreStore,
	}
	pass := rec.BeginRenderPass(gpu.RenderPassDesc{
		Label:            label,
		ColorAttachments: att[:],
	})
	pass.SetPipeline(pipe)
	pass.SetBindGroup(0, bg)
	pass.SetVertexBuffer(0, vb, 0)
	pass.Draw(3, 0)
	pass.End()
}

func postPutFloat32(dst []byte, off int, v float32) {
	binary.LittleEndian.PutUint32(dst[off:], math.Float32bits(v))
}

func postPutMat4(dst []byte, off int, m math3d.Mat4) {
	for i, f := range m {
		binary.LittleEndian.PutUint32(dst[off+i*4:], math.Float32bits(f))
	}
}

// postResolveColorFormat accepts only the intermediate formats every pass can render to and filter-sample on every backend: four filterable channels, because Depth of Field stores its Circle of Confusion in alpha. Integer formats do not match texture_2d<f32>, RGBA32Float is not filterable on WebGL 2, GLES 3.0 or baseline WebGPU, and R8/RG8/RG11B10 have no alpha.
func postResolveColorFormat(f gpu.TextureFormat) (gpu.TextureFormat, error) {
	switch f {
	case gpu.FormatUndefined:
		return gpu.FormatRGBA16Float, nil
	case gpu.FormatRGBA16Float, gpu.FormatRGBA8Unorm, gpu.FormatRGBA8UnormSRGB, gpu.FormatBGRA8Unorm, gpu.FormatBGRA8UnormSRGB:
		return f, nil
	}
	return gpu.FormatUndefined, fmt.Errorf("%w: unsupported color format %s (want RGBA16Float, RGBA8Unorm, RGBA8UnormSRGB, BGRA8Unorm or BGRA8UnormSRGB)", ErrInvalidPostProcess, f)
}

func postResolveOutputFormat(dev *gpu.Device, f gpu.TextureFormat) (gpu.TextureFormat, error) {
	if f == gpu.FormatUndefined {
		if dev != nil && dev.SurfaceFormat() != gpu.FormatUndefined {
			return dev.SurfaceFormat(), nil
		}
		return gpu.FormatRGBA8Unorm, nil
	}
	if f.IsDepthStencil() || f.IsCompressed() {
		return gpu.FormatUndefined, fmt.Errorf("%w: unsupported output format %s", ErrInvalidPostProcess, f)
	}
	return f, nil
}

func postResolveDepthFormat(f gpu.TextureFormat) (gpu.TextureFormat, error) {
	if f == gpu.FormatUndefined {
		return gpu.FormatDepth32Float, nil
	}
	if !f.IsDepth() {
		return gpu.FormatUndefined, fmt.Errorf("%w: depth format %s has no depth aspect", ErrInvalidPostProcess, f)
	}
	return f, nil
}

func postValidateSize(w, h uint32) error {
	if w == 0 || h == 0 {
		return fmt.Errorf("%w: dimensions %dx%d must be positive", ErrInvalidPostProcess, w, h)
	}
	return nil
}

// postDestFormat returns the format the final draw of a pass writes: OutputFormat for the swapchain (nil dst), otherwise dst's own format, which must be the pass's ColorFormat or OutputFormat because those are the only formats it has pipelines for.
func postDestFormat(dst *gpu.Texture, colorFmt, outFmt gpu.TextureFormat) (gpu.TextureFormat, error) {
	if dst == nil {
		return outFmt, nil
	}
	f := dst.Desc().Format
	if f != colorFmt && f != outFmt {
		return gpu.FormatUndefined, fmt.Errorf("%w: destination format %s is neither ColorFormat %s nor OutputFormat %s", ErrInvalidPostProcess, f, colorFmt, outFmt)
	}
	return f, nil
}

// postPickPipeline returns the pipeline built for dstFmt: inter targets colorFmt, out (nil when OutputFormat equals ColorFormat) targets OutputFormat.
func postPickPipeline(dstFmt, colorFmt gpu.TextureFormat, inter, out *gpu.Pipeline) *gpu.Pipeline {
	if dstFmt == colorFmt || out == nil {
		return inter
	}
	return out
}

// postCheckInputs rejects textures whose size differs from the pass size (texel steps and kernel radii are derived from it) and a destination that is also an input, which would read and write one texture in the same draw.
func postCheckInputs(w, h uint32, src, depth, dst *gpu.Texture) error {
	for _, in := range [...]struct {
		name string
		tex  *gpu.Texture
	}{{"source color", src}, {"depth", depth}, {"destination", dst}} {
		if in.tex == nil {
			continue
		}
		if d := in.tex.Desc(); d.Width != w || d.Height != h {
			return fmt.Errorf("%w: %s texture is %dx%d, pass is %dx%d", ErrInvalidPostProcess, in.name, d.Width, d.Height, w, h)
		}
	}
	if dst != nil && (dst == src || dst == depth) {
		return fmt.Errorf("%w: destination texture is also an input", ErrInvalidPostProcess)
	}
	return nil
}

func postCloseAll(closers ...interface{ Close() error }) error {
	var first error
	for _, c := range closers {
		if c == nil {
			continue
		}
		// Guard against typed nil pointers stored in the interface.
		switch v := c.(type) {
		case *gpu.Buffer:
			if v == nil {
				continue
			}
		case *gpu.Sampler:
			if v == nil {
				continue
			}
		case *gpu.Texture:
			if v == nil {
				continue
			}
		case *gpu.RenderTarget:
			if v == nil {
				continue
			}
		case *gpu.BindGroupLayout:
			if v == nil {
				continue
			}
		case *gpu.BindGroup:
			if v == nil {
				continue
			}
		case *gpu.Pipeline:
			if v == nil {
				continue
			}
		case *BloomPass:
			if v == nil {
				continue
			}
		case *SSAOPass:
			if v == nil {
				continue
			}
		case *SSRPass:
			if v == nil {
				continue
			}
		case *DepthOfFieldPass:
			if v == nil {
				continue
			}
		case *AnimePostPass:
			if v == nil {
				continue
			}
		}
		if err := c.Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// ============================================================================
// Bloom
// ============================================================================

// BloomConfig tunes the 3D bloom post-processing pass.
type BloomConfig struct {
	// Threshold is the minimum max-channel brightness that contributes to bloom (>= 0). Values above 1.0 target HDR emissive pixels in floating-point color targets.
	Threshold float32
	// SoftKnee controls the smooth transition width around Threshold in [0, 1]. 0 produces a hard cutoff; 0.5 produces a gradual shoulder.
	SoftKnee float32
	// Intensity scales the blurred glow added onto the scene color (>= 0). 0 leaves the scene unchanged.
	Intensity float32
	// Radius scales the separable Gaussian blur tap stride in texels (>= 0) when Mode is BloomModeGaussian. Above 1.5, passes at about a half, a quarter and so on of it run first, so that the taps leave no gaps between them.
	Radius float32
	// BlurPasses is the number of horizontal+vertical separable Gaussian iterations in [1, 8] when Mode is BloomModeGaussian. 0 defaults to 2.
	BlurPasses int
	// HalfRes runs bright extraction and Gaussian blur at half resolution (max(1, w/2) x max(1, h/2)) when Mode is BloomModeGaussian.
	HalfRes bool
	// Mode selects BloomModeGaussian (the zero-value default) or BloomModePyramid (progressive mip-chain 13-tap downsample + 3x3 tent upsample).
	Mode BloomMode
	// MipLevels is the number of pyramid downsample levels in [1, 8] when Mode is BloomModePyramid (0 defaults to 5, covering 1/2 .. 1/32, clamped at runtime to usable viewport mips).
	MipLevels int
	// FilterRadius scales the 3x3 tent upsample filter footprint in texels in [0, 8] when Mode is BloomModePyramid (0 defaults to 1.0).
	FilterRadius float32
	// KarisAverage enables Karis luminance-weighted 5-group averaging on the first 13-tap downsample pass in BloomModePyramid to eliminate HDR specular firefly flickering.
	KarisAverage bool
}

// DefaultBloomConfig returns balanced defaults for 3D bloom.
func DefaultBloomConfig() BloomConfig {
	return BloomConfig{
		Threshold:  0.8,
		SoftKnee:   0.5,
		Intensity:  0.6,
		Radius:     1.5,
		BlurPasses: 2,
		HalfRes:    true,
	}
}

// Validate checks that every field of c is finite and within its valid range. Every error wraps [ErrInvalidPostProcess].
func (c BloomConfig) Validate() error {
	if !finite(c.Threshold) || c.Threshold < 0 {
		return fmt.Errorf("%w: bloom Threshold %v must be finite and >= 0", ErrInvalidPostProcess, c.Threshold)
	}
	if !finite(c.SoftKnee) || c.SoftKnee < 0 || c.SoftKnee > 1 {
		return fmt.Errorf("%w: bloom SoftKnee %v must be finite and in [0, 1]", ErrInvalidPostProcess, c.SoftKnee)
	}
	if !finite(c.Intensity) || c.Intensity < 0 {
		return fmt.Errorf("%w: bloom Intensity %v must be finite and >= 0", ErrInvalidPostProcess, c.Intensity)
	}
	if !finite(c.Radius) || c.Radius < 0 {
		return fmt.Errorf("%w: bloom Radius %v must be finite and >= 0", ErrInvalidPostProcess, c.Radius)
	}
	if c.BlurPasses < 0 || c.BlurPasses > postMaxBloomBlurPasses {
		return fmt.Errorf("%w: bloom BlurPasses %d must be in [0, %d]", ErrInvalidPostProcess, c.BlurPasses, postMaxBloomBlurPasses)
	}
	if c.Mode != BloomModeGaussian && c.Mode != BloomModePyramid {
		return fmt.Errorf("%w: bloom Mode %d is invalid", ErrInvalidPostProcess, c.Mode)
	}
	if c.MipLevels < 0 || c.MipLevels > postMaxBloomMipLevels {
		return fmt.Errorf("%w: bloom MipLevels %d must be in [0, %d]", ErrInvalidPostProcess, c.MipLevels, postMaxBloomMipLevels)
	}
	if !finite(c.FilterRadius) || c.FilterRadius < 0 || c.FilterRadius > postMaxBloomFilterRadius {
		return fmt.Errorf("%w: bloom FilterRadius %v must be finite and in [0, %v]", ErrInvalidPostProcess, c.FilterRadius, postMaxBloomFilterRadius)
	}
	return nil
}

func (c BloomConfig) normalized() BloomConfig {
	if c.BlurPasses == 0 {
		c.BlurPasses = 2
	}
	if c.Mode == BloomModePyramid {
		if c.MipLevels == 0 {
			c.MipLevels = postDefaultBloomMipLevels
		}
		if c.FilterRadius == 0 {
			c.FilterRadius = postDefaultBloomFilterRadius
		}
	}
	return c
}

// BloomPassOptions configures [NewBloomPass].
type BloomPassOptions struct {
	Label        string
	Width        uint32
	Height       uint32
	ColorFormat  gpu.TextureFormat // internal blur target format: RGBA16Float (the default), RGBA8Unorm, RGBA8UnormSRGB, BGRA8Unorm or BGRA8UnormSRGB
	OutputFormat gpu.TextureFormat // destination format; defaults to dev.SurfaceFormat() or FormatRGBA8Unorm
	Retained     bool
	Config       BloomConfig
	// MaskTexture optionally provides a selective bloom mask texture; regions with max(R,G,B) == 0 are excluded from bloom extraction.
	MaskTexture *gpu.Texture
}

// BloomPass executes bright-pixel extraction, separable 9-tap Gaussian blur or progressive mip-chain pyramid blur (with optional Karis firefly suppression and selective bloom mask), and additive composition onto a destination target or swapchain.
type BloomPass struct {
	cx           *core.Scope
	baseScope    *core.Scope
	label        string
	width        uint32
	height       uint32
	blurW        uint32
	blurH        uint32
	colorFormat  gpu.TextureFormat
	outputFormat gpu.TextureFormat
	retained     bool
	cfg          BloomConfig

	vb           *gpu.Buffer
	linearSamp   *gpu.Sampler
	whiteMaskTex *gpu.Texture // 1x1 white fallback for unmasked extraction
	maskTex      *gpu.Texture // caller-provided optional selective bloom mask
	extractBuf   *gpu.Buffer
	horizBlurBuf *gpu.Buffer
	vertBlurBuf  *gpu.Buffer
	compBuf      *gpu.Buffer

	singleLayout *gpu.BindGroupLayout // uniform + 1 tex + 1 samp
	compLayout   *gpu.BindGroupLayout // uniform + 2 tex + 1 samp

	extractPipe *gpu.Pipeline
	blurPipe    *gpu.Pipeline
	compPipe    *gpu.Pipeline
	compOutPipe *gpu.Pipeline // nil when outputFormat == colorFormat

	pingRT *gpu.RenderTarget
	pongRT *gpu.RenderTarget

	horizBlurBG *gpu.BindGroup // reads pingRT
	vertBlurBG  *gpu.BindGroup // reads pongRT
	wide        []*bloomWideStep

	cachedExtractTex    *gpu.Texture
	cachedExtractSrcEp  uint32
	cachedExtractMask   *gpu.Texture
	cachedExtractMaskEp uint32
	cachedExtractBG     *gpu.BindGroup
	cachedCompTex       *gpu.Texture
	cachedCompSrcEp     uint32
	cachedCompGlow      *gpu.Texture
	cachedCompGlowEp    uint32
	cachedCompBG        *gpu.BindGroup

	pyr bloomPyrState

	extractLbl  string
	blurHLbl    string
	blurVLbl    string
	compLbl     string
	colorAtt    [1]gpu.ColorAttachment
	extractBufS [postBloomExtractUniformSize]byte
	hBufS       [postBloomBlurUniformSize]byte
	vBufS       [postBloomBlurUniformSize]byte
	compBufS    [postBloomCompositeUniformSize]byte
	lastExtract [postBloomExtractUniformSize]byte
	lastH       [postBloomBlurUniformSize]byte
	lastV       [postBloomBlurUniformSize]byte
	lastComp    [postBloomCompositeUniformSize]byte
	lastDev     *gpu.Device
	lastEpoch   uint32
	uniUploaded bool

	pipeScope        *core.Scope
	trackedTargets   trackedResourceSet
	trackedBuffers   trackedResourceSet
	trackedPipelines trackedResourceSet

	closed bool
}

// bloomWideStep is a blur iteration that a radius above bloomMaxFirstStride runs before the configured ones. Its uniforms are its own, since all of a frame's uniforms are written before its passes run.
type bloomWideStep struct {
	// buf holds the horizontal step at 0 and the vertical one at bloomWideVert, last what was written to it.
	buf  *gpu.Buffer
	last [bloomWideVert + postBloomBlurUniformSize]byte
	// h reads pingRT and v pongRT; both are nil after the targets or the pipelines changed.
	h, v *gpu.BindGroup
}

const (
	// bloomMaxFirstStride is the widest tap distance in texels that blurs without the wide steps, that of DefaultBloomConfig.
	bloomMaxFirstStride = 1.5
	// bloomWideVert is where the vertical uniforms of a bloomWideStep start: the largest offset alignment a device asks for.
	bloomWideVert = 256
)

// bloomWideStrides returns the tap distances to blur at before those of radius on a target whose longer side is size, smallest first, and none for a radius up to bloomMaxFirstStride. The first is 1, and each pass spreads a texel by 1.7 times its distance, which closes the gaps between taps twice as far apart. Distances are whole, since a tap between two texels of a halo still narrow takes a share of both and leaves ripples.
func bloomWideStrides(radius float32, size uint32) []float32 {
	if radius <= bloomMaxFirstStride {
		return nil
	}
	var out []float32
	// Taps farther apart than the target is long read its edge alone.
	for r := math.Ceil(float64(min(radius, float32(size)))); r > 1; {
		r = math.Ceil(r / 2)
		out = append(out, float32(r))
	}
	slices.Reverse(out)
	return out
}

// dropWideBindGroups leaves the wide steps without bind groups, which prepareWide makes anew, handing each to drop.
func (p *BloomPass) dropWideBindGroups(drop func(*gpu.BindGroup)) {
	for _, s := range p.wide {
		for _, bg := range []*gpu.BindGroup{s.h, s.v} {
			if bg != nil {
				drop(bg)
			}
		}
		s.h, s.v = nil, nil
	}
}

// prepareWide makes and fills what the wide steps of the current radius and target size need, and returns those steps. rewrite writes their uniforms whether or not they changed.
func (p *BloomPass) prepareWide(dev *gpu.Device, rewrite bool) ([]*bloomWideStep, error) {
	if !(p.cfg.Intensity > 0) {
		return nil, nil
	}
	strides := bloomWideStrides(p.cfg.Radius, max(p.blurW, p.blurH))
	for i, stride := range strides {
		fresh := i >= len(p.wide)
		if fresh {
			var buf *gpu.Buffer
			var err error
			label := fmt.Sprintf("%s.blur.wide%d", p.label, i)
			runInScope(p.baseScope, func() {
				if buf, err = dev.CreateBuffer(p.baseScope, gpu.BufferDesc{Label: label, Size: bloomWideVert + postBloomBlurUniformSize, Usage: gpu.UsageUniform | gpu.UsageCopyDst, Retained: p.retained}); err == nil {
					p.trackedBuffers.add(p.baseScope, GPUResource{Label: label, Kind: GPUResourceBuffer, Bytes: buf.Size(), Owner: "post_process"})
				}
			})
			if err != nil {
				return nil, err
			}
			p.wide = append(p.wide, &bloomWideStep{buf: buf})
		}
		s := p.wide[i]
		var data [bloomWideVert + postBloomBlurUniformSize]byte
		postPutFloat32(data[:], 0, stride/float32(p.blurW))
		postPutFloat32(data[:], bloomWideVert+4, stride/float32(p.blurH))
		if fresh || rewrite || s.last != data {
			dev.WriteBuffer(s.buf, 0, data[:])
			s.last = data
		}
		if s.h.Valid() && s.v.Valid() {
			continue
		}
		for _, d := range []struct {
			bg     **gpu.BindGroup
			offset uint64
			src    *gpu.Texture
			name   string
		}{{&s.h, 0, p.pingRT.Color, "h"}, {&s.v, bloomWideVert, p.pongRT.Color, "v"}} {
			var bg *gpu.BindGroup
			var err error
			runInScope(p.baseScope, func() {
				bg, err = dev.CreateBindGroupDesc(p.baseScope, gpu.BindGroupDesc{
					Label:  fmt.Sprintf("%s.blur.wide%d.%s", p.label, i, d.name),
					Layout: p.singleLayout,
					Entries: []gpu.BindGroupEntry{
						{Binding: 0, Buffer: s.buf, Offset: d.offset, Size: postBloomBlurUniformSize},
						{Binding: 1, Texture: d.src},
						{Binding: 2, Sampler: p.linearSamp},
					},
				})
			})
			if err != nil {
				return nil, err
			}
			if *d.bg != nil {
				p.retirePyr(bloomPyrRetired{bg: *d.bg})
			}
			*d.bg = bg
		}
	}
	return p.wide[:len(strides)], nil
}

// NewBloomPass creates a scope-owned [BloomPass] on dev.
func NewBloomPass(cx *core.Scope, dev *gpu.Device, opts BloomPassOptions) (*BloomPass, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidPostProcess)
	}
	if err := postValidateSize(opts.Width, opts.Height); err != nil {
		return nil, err
	}
	if err := opts.Config.Validate(); err != nil {
		return nil, err
	}
	if err := bloomValidateMaskTexture(opts.MaskTexture); err != nil {
		return nil, err
	}
	colorFmt, err := postResolveColorFormat(opts.ColorFormat)
	if err != nil {
		return nil, err
	}
	outFmt, err := postResolveOutputFormat(dev, opts.OutputFormat)
	if err != nil {
		return nil, err
	}
	shaders, err := getPostBloomShaders()
	if err != nil {
		return nil, err
	}

	label := opts.Label
	if label == "" {
		label = "render3d.bloom"
	}

	baseScope := ownedChildScope(cx)
	p := &BloomPass{
		cx:           cx,
		baseScope:    baseScope,
		label:        label,
		extractLbl:   label + ".extract",
		blurHLbl:     label + ".blur.h",
		blurVLbl:     label + ".blur.v",
		compLbl:      label + ".composite",
		width:        opts.Width,
		height:       opts.Height,
		colorFormat:  colorFmt,
		outputFormat: outFmt,
		retained:     opts.Retained,
		cfg:          opts.Config.normalized(),
		maskTex:      opts.MaskTexture,
	}

	runInScope(baseScope, func() {
		p.vb, err = createPostFullscreenVB(baseScope, dev, opts.Retained)
		if err != nil {
			return
		}
		p.trackedBuffers.add(baseScope, GPUResource{Label: label + ".vb", Kind: GPUResourceBuffer, Bytes: p.vb.Size(), Owner: "post_process"})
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
		p.whiteMaskTex, err = dev.CreateTexture(baseScope, gpu.TextureDesc{
			Label:     label + ".mask.fallback",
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
		p.trackedBuffers.add(baseScope, GPUResource{
			Label:  label + ".mask.fallback",
			Kind:   GPUResourceTexture,
			Bytes:  gpu.FormatRGBA8Unorm.ByteSize(1, 1),
			Format: gpu.FormatRGBA8Unorm.String(),
			Owner:  "post_process",
		})
		whitePx := [4]byte{255, 255, 255, 255}
		dev.WriteTextureMip(p.whiteMaskTex, 0, 0, whitePx[:], 4)

		mkUniform := func(name string, size uint64) (*gpu.Buffer, error) {
			buf, uErr := dev.CreateBuffer(baseScope, gpu.BufferDesc{
				Label:    label + "." + name,
				Size:     size,
				Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
				Retained: opts.Retained,
			})
			if uErr == nil {
				p.trackedBuffers.add(baseScope, GPUResource{Label: label + "." + name, Kind: GPUResourceBuffer, Bytes: buf.Size(), Owner: "post_process"})
			}
			return buf, uErr
		}
		if p.extractBuf, err = mkUniform("extract.u", postBloomExtractUniformSize); err != nil {
			return
		}
		if p.horizBlurBuf, err = mkUniform("blur.h.u", postBloomBlurUniformSize); err != nil {
			return
		}
		if p.vertBlurBuf, err = mkUniform("blur.v.u", postBloomBlurUniformSize); err != nil {
			return
		}
		p.compBuf, err = mkUniform("comp.u", postBloomCompositeUniformSize)
	})
	if err != nil {
		_ = p.Close()
		return nil, err
	}

	if err := p.buildPipelines(dev, shaders); err != nil {
		_ = p.Close()
		return nil, err
	}
	if err := p.allocTargets(dev); err != nil {
		_ = p.Close()
		return nil, err
	}
	if p.cfg.Mode == BloomModePyramid {
		if err := p.ensurePyrMips(dev, false); err != nil {
			_ = p.Close()
			return nil, err
		}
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

func (p *BloomPass) buildPipelines(dev *gpu.Device, shaders *postShaderCache) error {
	nextScope := ownedChildScope(p.baseScope)
	var (
		singleLayout *gpu.BindGroupLayout
		compLayout   *gpu.BindGroupLayout
		extractPipe  *gpu.Pipeline
		blurPipe     *gpu.Pipeline
		compPipe     *gpu.Pipeline
		compOutPipe  *gpu.Pipeline
		err          error
	)
	runInScope(nextScope, func() {
		singleLayout, err = dev.CreateBindGroupLayoutDesc(nextScope, gpu.BindGroupLayoutDesc{
			Label: p.label + ".single",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
			Retained: p.retained,
		})
		if err != nil {
			return
		}
		compLayout, err = dev.CreateBindGroupLayoutDesc(nextScope, gpu.BindGroupLayoutDesc{
			Label: p.label + ".comp",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
			Retained: p.retained,
		})
		if err != nil {
			return
		}
		extractPipe, err = createPostPipelineRetained(nextScope, dev, p.label+".extract", shaders.bloomExtract, "fs_bloom_extract", compLayout, p.colorFormat, p.retained)
		if err != nil {
			return
		}
		blurPipe, err = createPostPipelineRetained(nextScope, dev, p.label+".blur", shaders.bloomBlur, "fs_bloom_blur", singleLayout, p.colorFormat, p.retained)
		if err != nil {
			return
		}
		compPipe, err = createPostPipelineRetained(nextScope, dev, p.label+".comp", shaders.bloomComposite, "fs_bloom_composite", compLayout, p.colorFormat, p.retained)
		if err != nil {
			return
		}
		if p.outputFormat != p.colorFormat {
			compOutPipe, err = createPostPipelineRetained(nextScope, dev, p.label+".comp.out", shaders.bloomComposite, "fs_bloom_composite", compLayout, p.outputFormat, p.retained)
		}
	})
	if err != nil {
		_ = postCloseAll(compOutPipe, compPipe, blurPipe, extractPipe, compLayout, singleLayout)
		disposeScope(nextScope)
		return err
	}
	p.trackedPipelines.release()
	p.dropWideBindGroups(func(bg *gpu.BindGroup) { _ = bg.Close() })
	_ = postCloseAll(p.cachedExtractBG, p.cachedCompBG, p.horizBlurBG, p.vertBlurBG,
		p.extractPipe, p.blurPipe, p.compPipe, p.compOutPipe, p.singleLayout, p.compLayout)
	disposeScope(p.pipeScope)
	p.pipeScope = nextScope
	p.singleLayout = singleLayout
	p.compLayout = compLayout
	p.extractPipe = extractPipe
	p.blurPipe = blurPipe
	p.compPipe = compPipe
	p.compOutPipe = compOutPipe
	runInScope(nextScope, func() {
		p.trackedPipelines.addPipeline(nextScope, p.label+".extract", "post_process")
		p.trackedPipelines.addPipeline(nextScope, p.label+".blur", "post_process")
		p.trackedPipelines.addPipeline(nextScope, p.label+".comp", "post_process")
		if compOutPipe != nil {
			p.trackedPipelines.addPipeline(nextScope, p.label+".comp.out", "post_process")
		}
	})
	p.horizBlurBG = nil
	p.vertBlurBG = nil
	p.cachedExtractTex = nil
	p.cachedExtractMask = nil
	p.cachedExtractBG = nil
	p.cachedCompTex = nil
	p.cachedCompGlow = nil
	p.cachedCompBG = nil
	return nil
}

func (p *BloomPass) rebuildBlurBindGroups(dev *gpu.Device) error {
	var (
		hBG, vBG *gpu.BindGroup
		err      error
	)
	runInScope(p.baseScope, func() {
		hBG, err = dev.CreateBindGroupDesc(p.baseScope, gpu.BindGroupDesc{
			Label:  p.label + ".blur.h",
			Layout: p.singleLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: p.horizBlurBuf, Size: postBloomBlurUniformSize},
				{Binding: 1, Texture: p.pingRT.Color},
				{Binding: 2, Sampler: p.linearSamp},
			},
		})
		if err != nil {
			return
		}
		vBG, err = dev.CreateBindGroupDesc(p.baseScope, gpu.BindGroupDesc{
			Label:  p.label + ".blur.v",
			Layout: p.singleLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: p.vertBlurBuf, Size: postBloomBlurUniformSize},
				{Binding: 1, Texture: p.pongRT.Color},
				{Binding: 2, Sampler: p.linearSamp},
			},
		})
	})
	if err != nil {
		_ = postCloseAll(hBG, vBG)
		return err
	}
	if p.horizBlurBG != nil {
		p.retirePyr(bloomPyrRetired{bg: p.horizBlurBG})
	}
	if p.vertBlurBG != nil {
		p.retirePyr(bloomPyrRetired{bg: p.vertBlurBG})
	}
	p.horizBlurBG = hBG
	p.vertBlurBG = vBG
	return nil
}

func (p *BloomPass) allocTargets(dev *gpu.Device) error {
	bw, bh := p.width, p.height
	if p.cfg.HalfRes {
		bw = max(1, bw/2)
		bh = max(1, bh/2)
	}
	var (
		ping, pong *gpu.RenderTarget
		err        error
	)
	runInScope(p.baseScope, func() {
		ping, err = dev.CreateRenderTarget(p.baseScope, gpu.RenderTargetDesc{
			Label:       p.label + ".ping",
			Width:       bw,
			Height:      bh,
			ColorFormat: p.colorFormat,
			Retained:    p.retained,
		})
		if err != nil {
			return
		}
		pong, err = dev.CreateRenderTarget(p.baseScope, gpu.RenderTargetDesc{
			Label:       p.label + ".pong",
			Width:       bw,
			Height:      bh,
			ColorFormat: p.colorFormat,
			Retained:    p.retained,
		})
	})
	if err != nil {
		_ = postCloseAll(ping, pong)
		return err
	}
	p.dropWideBindGroups(func(bg *gpu.BindGroup) { p.retirePyr(bloomPyrRetired{bg: bg}) })
	if p.horizBlurBG != nil {
		p.retirePyr(bloomPyrRetired{bg: p.horizBlurBG})
	}
	if p.vertBlurBG != nil {
		p.retirePyr(bloomPyrRetired{bg: p.vertBlurBG})
	}
	if p.cachedCompBG != nil {
		p.retirePyr(bloomPyrRetired{bg: p.cachedCompBG})
	}
	if p.pingRT != nil {
		p.retirePyr(bloomPyrRetired{rt: p.pingRT})
	}
	if p.pongRT != nil {
		p.retirePyr(bloomPyrRetired{rt: p.pongRT})
	}
	p.trackedTargets.release()
	runInScope(p.baseScope, func() {
		p.trackedTargets.addRenderTarget(p.baseScope, p.label+".ping", "post_target", bw, bh, p.colorFormat, gpu.FormatUndefined, 1)
		p.trackedTargets.addRenderTarget(p.baseScope, p.label+".pong", "post_target", bw, bh, p.colorFormat, gpu.FormatUndefined, 1)
	})
	p.blurW, p.blurH = bw, bh
	p.pingRT = ping
	p.pongRT = pong
	p.horizBlurBG = nil
	p.vertBlurBG = nil
	p.cachedCompTex = nil
	p.cachedCompGlow = nil
	p.cachedCompBG = nil
	return p.rebuildBlurBindGroups(dev)
}

// Config returns the pass's current normalized [BloomConfig].
func (p *BloomPass) Config() BloomConfig {
	if p == nil {
		return BloomConfig{}
	}
	return p.cfg
}

// SetConfig validates and updates the bloom parameters. Changing [BloomConfig.HalfRes], [BloomConfig.Mode], or [BloomConfig.MipLevels] takes effect on the next [BloomPass.Resize] or [BloomPass.Apply].
func (p *BloomPass) SetConfig(cfg BloomConfig) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: bloom pass is not valid", ErrInvalidPostProcess)
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	p.cfg = cfg.normalized()
	return nil
}

// SetMaskTexture sets (or clears when mask is nil) the optional selective bloom
// mask texture used by [BloomPass.Apply]. Pixels where max(R, G, B) == 0 are
// excluded from bloom extraction.
func (p *BloomPass) SetMaskTexture(mask *gpu.Texture) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: bloom pass is not valid", ErrInvalidPostProcess)
	}
	if err := bloomValidateMaskTexture(mask); err != nil {
		return err
	}
	p.maskTex = mask
	return nil
}

// MaskTexture returns the currently configured selective bloom mask texture, or nil.
func (p *BloomPass) MaskTexture() *gpu.Texture {
	if p == nil || p.closed {
		return nil
	}
	return p.maskTex
}

// MipLevelCount returns the active pyramid mip level count (0 when Mode is BloomModeGaussian or no pyramid targets have been allocated yet).
func (p *BloomPass) MipLevelCount() int {
	if p == nil || p.closed || p.cfg.Mode != BloomModePyramid {
		return 0
	}
	return len(p.pyr.downRT)
}

// BeginFrame resets the pyramid dynamic uniform ring cursor and releases any
// GPU targets, buffers, or bind groups retired during previous frames.
func (p *BloomPass) BeginFrame() {
	if p == nil || p.closed {
		return
	}
	p.pyr.frameStarted = true
	p.pyr.ring.cursor = 0
	_ = p.drainPyrRetired()
}

// Width returns the configured scene width in pixels.
func (p *BloomPass) Width() uint32 {
	if p == nil {
		return 0
	}
	return p.width
}

// Height returns the configured scene height in pixels.
func (p *BloomPass) Height() uint32 {
	if p == nil {
		return 0
	}
	return p.height
}

// Valid reports whether the pass is open and its GPU resources are live.
func (p *BloomPass) Valid() bool {
	return p != nil && !p.closed &&
		p.vb.Valid() && p.pingRT.Valid() && p.pongRT.Valid() &&
		p.extractPipe.Valid() && p.blurPipe.Valid() && p.compPipe.Valid() &&
		(p.compOutPipe == nil || p.compOutPipe.Valid())
}

func (p *BloomPass) ensureLive(dev *gpu.Device) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: bloom pass is not valid", ErrInvalidPostProcess)
	}
	if p.Valid() && p.horizBlurBG.Valid() && p.vertBlurBG.Valid() {
		return nil
	}
	if !p.retained || !p.vb.Valid() || !p.pingRT.Valid() || !p.pongRT.Valid() {
		return fmt.Errorf("%w: bloom pass is not valid", ErrInvalidPostProcess)
	}
	shaders, err := getPostBloomShaders()
	if err != nil {
		return err
	}
	if err := p.buildPipelines(dev, shaders); err != nil {
		return err
	}
	return p.rebuildBlurBindGroups(dev)
}

// Resize recreates the pass's offscreen blur render targets (and pyramid mips when in BloomModePyramid) for a new scene size.
func (p *BloomPass) Resize(dev *gpu.Device, width, height uint32) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: bloom pass is not valid", ErrInvalidPostProcess)
	}
	if err := postValidateSize(width, height); err != nil {
		return err
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	wantBW, wantBH := width, height
	if p.cfg.HalfRes {
		wantBW = max(1, width/2)
		wantBH = max(1, height/2)
	}
	sameGaussian := p.width == width && p.height == height && p.blurW == wantBW && p.blurH == wantBH && p.Valid()
	if sameGaussian && p.cfg.Mode != BloomModePyramid {
		return nil
	}
	if !p.singleLayout.Valid() && p.retained {
		shaders, err := getPostBloomShaders()
		if err != nil {
			return err
		}
		if err := p.buildPipelines(dev, shaders); err != nil {
			return err
		}
	}
	oldW, oldH := p.width, p.height
	p.width, p.height = width, height
	if p.cfg.Mode == BloomModePyramid {
		if err := p.ensurePyrMips(dev, true); err != nil {
			p.width, p.height = oldW, oldH
			return err
		}
	}
	if !sameGaussian {
		if err := p.allocTargets(dev); err != nil {
			p.width, p.height = oldW, oldH
			if p.cfg.Mode == BloomModePyramid {
				_ = p.ensurePyrMips(dev, true)
			}
			return err
		}
	}
	return nil
}

// Apply runs bright extraction, Gaussian or mip-pyramid blur (using any selective mask configured via [BloomPass.SetMaskTexture]), and additive composite from srcColor into dstColor. A nil dstColor writes to the swapchain in OutputFormat, and a texture dstColor must be in ColorFormat or OutputFormat. Every texture must have the pass size and dstColor cannot also be an input; otherwise Apply returns an error wrapping [ErrInvalidPostProcess].
func (p *BloomPass) Apply(dev *gpu.Device, rec RenderPassRecorder, srcColor, dstColor *gpu.Texture) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: bloom pass is not valid", ErrInvalidPostProcess)
	}
	dstFmt, err := postDestFormat(dstColor, p.colorFormat, p.outputFormat)
	if err != nil {
		return err
	}
	return p.applyToWithMask(dev, rec, srcColor, p.maskTex, dstColor, dstFmt)
}

// ApplyWithMask runs bloom from srcColor into dstColor using an explicit selective
// bloom mask texture (nil disables masking for this call). Regions where the mask's
// max(R, G, B) is 0 do not contribute to bloom glow.
func (p *BloomPass) ApplyWithMask(dev *gpu.Device, rec RenderPassRecorder, srcColor, maskTex, dstColor *gpu.Texture) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: bloom pass is not valid", ErrInvalidPostProcess)
	}
	dstFmt, err := postDestFormat(dstColor, p.colorFormat, p.outputFormat)
	if err != nil {
		return err
	}
	return p.applyToWithMask(dev, rec, srcColor, maskTex, dstColor, dstFmt)
}

func (p *BloomPass) applyTo(dev *gpu.Device, rec RenderPassRecorder, srcColor, dstColor *gpu.Texture, dstFmt gpu.TextureFormat) error {
	return p.applyToWithMask(dev, rec, srcColor, p.maskTex, dstColor, dstFmt)
}

func (p *BloomPass) applyToWithMask(dev *gpu.Device, rec RenderPassRecorder, srcColor, maskTex, dstColor *gpu.Texture, dstFmt gpu.TextureFormat) error {
	pushDebugGroup(rec, "render3d.post.bloom")
	defer popDebugGroup(rec)
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if err := p.ensureLive(dev); err != nil {
		return err
	}
	if rec == nil {
		return fmt.Errorf("%w: nil render pass recorder", ErrInvalidPostProcess)
	}
	if srcColor == nil || !srcColor.Valid() {
		return fmt.Errorf("%w: invalid source color texture", ErrInvalidPostProcess)
	}
	if dstColor != nil && !dstColor.Valid() {
		return fmt.Errorf("%w: invalid destination texture", ErrInvalidPostProcess)
	}
	if err := bloomValidateMaskTexture(maskTex); err != nil {
		return err
	}
	if maskTex != nil && dstColor != nil && maskTex == dstColor {
		return fmt.Errorf("%w: destination texture is also an input", ErrInvalidPostProcess)
	}
	if err := postCheckInputs(p.width, p.height, srcColor, nil, dstColor); err != nil {
		return err
	}

	if p.cfg.Mode == BloomModePyramid {
		return p.applyPyramid(dev, rec, srcColor, maskTex, dstColor, dstFmt)
	}

	// Ensure half-res/full-res internal targets match current config.
	wantBW, wantBH := p.width, p.height
	if p.cfg.HalfRes {
		wantBW = max(1, p.width/2)
		wantBH = max(1, p.height/2)
	}
	if p.blurW != wantBW || p.blurH != wantBH {
		if err := p.allocTargets(dev); err != nil {
			return err
		}
	}

	// Upload uniforms (each pass reads its own dedicated uniform buffer, skipping unchanged writes in steady state).
	postPutFloat32(p.extractBufS[:], 0, p.cfg.Threshold)
	postPutFloat32(p.extractBufS[:], 4, p.cfg.SoftKnee)
	var maskFlag float32
	if maskTex != nil {
		maskFlag = 1
	}
	postPutFloat32(p.extractBufS[:], 8, maskFlag)

	stepX := p.cfg.Radius / float32(p.blurW)
	stepY := p.cfg.Radius / float32(p.blurH)
	postPutFloat32(p.hBufS[:], 0, stepX)
	postPutFloat32(p.hBufS[:], 4, 0)
	postPutFloat32(p.vBufS[:], 0, 0)
	postPutFloat32(p.vBufS[:], 4, stepY)
	postPutFloat32(p.compBufS[:], 0, p.cfg.Intensity)

	epoch := dev.Epoch()
	needAll := !p.uniUploaded || p.lastDev != dev || p.lastEpoch != epoch
	if needAll || p.lastExtract != p.extractBufS {
		dev.WriteBuffer(p.extractBuf, 0, p.extractBufS[:])
		p.lastExtract = p.extractBufS
	}
	if needAll || p.lastH != p.hBufS {
		dev.WriteBuffer(p.horizBlurBuf, 0, p.hBufS[:])
		p.lastH = p.hBufS
	}
	if needAll || p.lastV != p.vBufS {
		dev.WriteBuffer(p.vertBlurBuf, 0, p.vBufS[:])
		p.lastV = p.vBufS
	}
	wide, err := p.prepareWide(dev, needAll)
	if err != nil {
		return err
	}
	if needAll || p.lastComp != p.compBufS {
		dev.WriteBuffer(p.compBuf, 0, p.compBufS[:])
		p.lastComp = p.compBufS
	}
	p.lastDev = dev
	p.lastEpoch = epoch
	p.uniUploaded = true

	boundMask := maskTex
	if boundMask == nil {
		boundMask = p.whiteMaskTex
	}
	srcEp := srcColor.Epoch()
	maskEp := boundMask.Epoch()
	if p.cachedExtractTex != srcColor || p.cachedExtractSrcEp != srcEp || p.cachedExtractMask != boundMask || p.cachedExtractMaskEp != maskEp || !p.cachedExtractBG.Valid() {
		var (
			bg  *gpu.BindGroup
			err error
		)
		runInScope(p.baseScope, func() {
			bg, err = dev.CreateBindGroupDesc(p.baseScope, gpu.BindGroupDesc{
				Label:  p.label + ".extract.bg",
				Layout: p.compLayout,
				Entries: []gpu.BindGroupEntry{
					{Binding: 0, Buffer: p.extractBuf, Size: postBloomExtractUniformSize},
					{Binding: 1, Texture: srcColor},
					{Binding: 2, Texture: boundMask},
					{Binding: 3, Sampler: p.linearSamp},
				},
			})
		})
		if err != nil {
			return err
		}
		if p.cachedExtractBG != nil {
			p.retirePyr(bloomPyrRetired{bg: p.cachedExtractBG})
		}
		p.cachedExtractTex = srcColor
		p.cachedExtractSrcEp = srcEp
		p.cachedExtractMask = boundMask
		p.cachedExtractMaskEp = maskEp
		p.cachedExtractBG = bg
	}
	glowEp := p.pingRT.Color.Epoch()
	if p.cachedCompTex != srcColor || p.cachedCompSrcEp != srcEp || p.cachedCompGlow != p.pingRT.Color || p.cachedCompGlowEp != glowEp || !p.cachedCompBG.Valid() {
		var (
			bg  *gpu.BindGroup
			err error
		)
		runInScope(p.baseScope, func() {
			bg, err = dev.CreateBindGroupDesc(p.baseScope, gpu.BindGroupDesc{
				Label:  p.label + ".comp.bg",
				Layout: p.compLayout,
				Entries: []gpu.BindGroupEntry{
					{Binding: 0, Buffer: p.compBuf, Size: postBloomCompositeUniformSize},
					{Binding: 1, Texture: srcColor},
					{Binding: 2, Texture: p.pingRT.Color},
					{Binding: 3, Sampler: p.linearSamp},
				},
			})
		})
		if err != nil {
			return err
		}
		if p.cachedCompBG != nil {
			p.retirePyr(bloomPyrRetired{bg: p.cachedCompBG})
		}
		p.cachedCompTex = srcColor
		p.cachedCompSrcEp = srcEp
		p.cachedCompGlow = p.pingRT.Color
		p.cachedCompGlowEp = glowEp
		p.cachedCompBG = bg
	}

	// 1. Bright extract -> pingRT.
	drawPostFullscreenScratch(rec, p.extractLbl, p.pingRT.Color, p.extractPipe, p.cachedExtractBG, p.vb, &p.colorAtt)

	// 2. Separable Gaussian blur iterations: pingRT -> pongRT -> pingRT.
	for _, s := range wide {
		drawPostFullscreenScratch(rec, p.blurHLbl, p.pongRT.Color, p.blurPipe, s.h, p.vb, &p.colorAtt)
		drawPostFullscreenScratch(rec, p.blurVLbl, p.pingRT.Color, p.blurPipe, s.v, p.vb, &p.colorAtt)
	}
	if p.cfg.Intensity > 0 && p.cfg.Radius > 0 {
		for range p.cfg.BlurPasses {
			drawPostFullscreenScratch(rec, p.blurHLbl, p.pongRT.Color, p.blurPipe, p.horizBlurBG, p.vb, &p.colorAtt)
			drawPostFullscreenScratch(rec, p.blurVLbl, p.pingRT.Color, p.blurPipe, p.vertBlurBG, p.vb, &p.colorAtt)
		}
	}

	// 3. Additive composite -> dstColor (or swapchain).
	pipe := postPickPipeline(dstFmt, p.colorFormat, p.compPipe, p.compOutPipe)
	drawPostFullscreenScratch(rec, p.compLbl, dstColor, pipe, p.cachedCompBG, p.vb, &p.colorAtt)
	return nil
}

// Close releases all GPU resources owned by p. It is safe to call on a nil receiver or more than once.
func (p *BloomPass) Close() error {
	if p == nil || p.closed {
		return nil
	}
	p.closed = true
	pyrErr := p.closePyramid()
	p.trackedPipelines.release()
	p.trackedTargets.release()
	p.trackedBuffers.release()
	p.cachedExtractTex = nil
	p.cachedExtractMask = nil
	p.cachedCompTex = nil
	p.cachedCompGlow = nil
	p.maskTex = nil
	p.dropWideBindGroups(func(bg *gpu.BindGroup) { _ = bg.Close() })
	for _, s := range p.wide {
		_ = s.buf.Close()
	}
	p.wide = nil
	err := postCloseAll(
		p.cachedExtractBG, p.cachedCompBG, p.horizBlurBG, p.vertBlurBG,
		p.pingRT, p.pongRT, p.whiteMaskTex,
		p.extractPipe, p.blurPipe, p.compPipe, p.compOutPipe,
		p.singleLayout, p.compLayout,
		p.extractBuf, p.horizBlurBuf, p.vertBlurBuf, p.compBuf,
		p.linearSamp, p.vb,
	)
	disposeScope(p.pipeScope)
	p.pipeScope = nil
	disposeScope(p.baseScope)
	p.baseScope = nil
	return errors.Join(pyrErr, err)
}

// ============================================================================
// SSAO
// ============================================================================

// SSAOConfig tunes screen-space ambient occlusion from a 3D depth buffer.
type SSAOConfig struct {
	// Radius is the view-space sampling hemisphere radius in world units (> 0). Default: 0.6.
	Radius float32
	// Bias offsets depth comparisons in view-space units to suppress self-occlusion acne (>= 0). Default: 0.025.
	Bias float32
	// Intensity scales the occlusion darkening strength in [0, 4]. 0 leaves the scene unchanged. Default: 1.2.
	Intensity float32
	// Power raises ambient visibility (ao^Power) to tune crevice contrast (> 0). Default: 1.5.
	Power float32
	// SampleCount is the number of deterministic hemisphere kernel samples in [4, 16]. 0 defaults to 12.
	SampleCount int
	// BlurRadius is the depth-aware bilateral blur half-width in texels in [0, 4]. 0 disables blur.
	BlurRadius int
	// DepthThreshold is the view-space depth tolerance for bilateral blur edge preservation (> 0). Default: 0.2.
	DepthThreshold float32
	// HalfRes evaluates raw SSAO and bilateral blur at half width/height (1/4 pixel count) and bilinearly upsamples during compositing. Default: false.
	HalfRes bool
	// Near and Far are fallback perspective clip planes used only when ProjMatrix is zero; the fallback projection also assumes a 60-degree vertical field of view and the pass's aspect ratio, so set ProjMatrix whenever the camera differs from that.
	Near float32
	Far  float32
	// ProjMatrix is the camera's [0, 1] NDC depth projection matrix (e.g. cam.ProjMatrix()). It is captured when the config is set, so refresh it with [SSAOPass.SetConfig] or [PostStack3D.SetCamera] whenever the projection changes, such as after a resize changes the camera's aspect ratio.
	ProjMatrix math3d.Mat4
	// InvProjMatrix optionally supplies ProjMatrix.Inverse(); when zero, it is computed from ProjMatrix.
	InvProjMatrix math3d.Mat4
}

// DefaultSSAOConfig returns balanced defaults for 3D SSAO.
func DefaultSSAOConfig() SSAOConfig {
	return SSAOConfig{
		Radius:         0.6,
		Bias:           0.025,
		Intensity:      1.2,
		Power:          1.5,
		SampleCount:    12,
		BlurRadius:     2,
		DepthThreshold: 0.2,
		Near:           0.1,
		Far:            100.0,
	}
}

// SSAOConfigFromCamera initializes an [SSAOConfig] using cam's projection matrix and the clip planes that matrix uses, combined with [DefaultSSAOConfig] quality settings.
func SSAOConfigFromCamera(cam *scene3d.Camera) SSAOConfig {
	cfg := DefaultSSAOConfig()
	if cam != nil {
		cfg.ProjMatrix = cam.ProjMatrix()
		if near, far, ortho, _ := postClipPlanes(cfg.ProjMatrix); !ortho {
			cfg.Near, cfg.Far = near, far
		}
	}
	return cfg
}

// postClipPlanes recovers the near and far planes, projection kind, and reversed-Z flag from a [0, 1]-depth projection built by [math3d.Perspective], [math3d.PerspectiveReversedZO], [math3d.Ortho], or [math3d.OrthoReversedZO]. Reading them from the matrix, not from [scene3d.Projection]'s fields, keeps them equal to what the depth buffer holds when the projection fills in defaults for zero or out-of-range fields.
func postClipPlanes(m math3d.Mat4) (near, far float32, ortho, reversedZ bool) {
	a, b := m[10], m[14]
	if m[11] == 0 && m[15] == 1 {
		if a > 0 {
			// Reversed-Z orthographic: a = 1/(far-near), b = far/(far-near).
			far = b / a
			return far - 1/a, far, true, true
		}
		// Forward-Z orthographic: a = -1/(far-near), b = -near/(far-near).
		near = b / a
		return near, near - 1/a, true, false
	}
	if b > 0 {
		// Reversed-Z perspective: a = near/(far-near) (or 0 for +Inf far), b = far*near/(far-near) (or near).
		if a <= 1e-7 {
			return b, b * 1e6, false, true
		}
		return b / (a + 1), b / a, false, true
	}
	// Forward-Z perspective: a = -far/(far-near), b = -far*near/(far-near).
	return b / a, b / (a + 1), false, false
}

// Validate checks that every field of c is finite and within its valid range. Every error wraps [ErrInvalidPostProcess].
func (c SSAOConfig) Validate() error {
	if !finite(c.Radius) || c.Radius <= 0 {
		return fmt.Errorf("%w: ssao Radius %v must be finite and > 0", ErrInvalidPostProcess, c.Radius)
	}
	if !finite(c.Bias) || c.Bias < 0 {
		return fmt.Errorf("%w: ssao Bias %v must be finite and >= 0", ErrInvalidPostProcess, c.Bias)
	}
	if !finite(c.Intensity) || c.Intensity < 0 || c.Intensity > 4 {
		return fmt.Errorf("%w: ssao Intensity %v must be finite and in [0, 4]", ErrInvalidPostProcess, c.Intensity)
	}
	if !finite(c.Power) || c.Power <= 0 {
		return fmt.Errorf("%w: ssao Power %v must be finite and > 0", ErrInvalidPostProcess, c.Power)
	}
	if c.SampleCount != 0 && (c.SampleCount < postMinSSAOSamples || c.SampleCount > postMaxSSAOSamples) {
		return fmt.Errorf("%w: ssao SampleCount %d must be 0 or in [%d, %d]", ErrInvalidPostProcess, c.SampleCount, postMinSSAOSamples, postMaxSSAOSamples)
	}
	if c.BlurRadius < 0 || c.BlurRadius > postMaxSSAOBlurRadius {
		return fmt.Errorf("%w: ssao BlurRadius %d must be in [0, %d]", ErrInvalidPostProcess, c.BlurRadius, postMaxSSAOBlurRadius)
	}
	if !finite(c.DepthThreshold) || c.DepthThreshold < 0 {
		return fmt.Errorf("%w: ssao DepthThreshold %v must be finite and >= 0", ErrInvalidPostProcess, c.DepthThreshold)
	}
	if c.ProjMatrix != (math3d.Mat4{}) {
		for _, f := range c.ProjMatrix {
			if !finite(f) {
				return fmt.Errorf("%w: ssao ProjMatrix contains non-finite value", ErrInvalidPostProcess)
			}
		}
		if c.InvProjMatrix == (math3d.Mat4{}) {
			if _, ok := c.ProjMatrix.Inverse(); !ok {
				return fmt.Errorf("%w: ssao ProjMatrix is singular", ErrInvalidPostProcess)
			}
		}
	} else {
		if !finite(c.Near) || !finite(c.Far) || c.Near <= 0 || c.Far <= c.Near {
			return fmt.Errorf("%w: ssao requires invertible ProjMatrix or 0 < Near < Far (got Near=%v, Far=%v)", ErrInvalidPostProcess, c.Near, c.Far)
		}
	}
	if c.InvProjMatrix != (math3d.Mat4{}) {
		for _, f := range c.InvProjMatrix {
			if !finite(f) {
				return fmt.Errorf("%w: ssao InvProjMatrix contains non-finite value", ErrInvalidPostProcess)
			}
		}
	}
	return nil
}

func (c SSAOConfig) normalized() SSAOConfig {
	if c.SampleCount == 0 {
		c.SampleCount = 12
	}
	if c.DepthThreshold == 0 {
		c.DepthThreshold = 0.2
	}
	return c
}

func (c SSAOConfig) resolveMatrices(w, h uint32) (proj, invProj math3d.Mat4) {
	if c.ProjMatrix != (math3d.Mat4{}) {
		proj = c.ProjMatrix
	} else {
		aspect := float32(w) / float32(max(h, 1))
		proj = math3d.Perspective(math3d.DegToRad(60), aspect, c.Near, c.Far)
	}
	if c.InvProjMatrix != (math3d.Mat4{}) {
		invProj = c.InvProjMatrix
	} else if inv, ok := proj.Inverse(); ok {
		invProj = inv
	} else {
		invProj = math3d.Mat4Identity()
	}
	return proj, invProj
}

// buildSSAOKernel generates a deterministic low-discrepancy hemisphere sample kernel in tangent space (+Z along surface normal) with samples concentrated closer to the origin.
func buildSSAOKernel(count int) [postMaxSSAOSamples][4]float32 {
	var out [postMaxSSAOSamples][4]float32
	if count < 1 {
		count = 1
	}
	if count > postMaxSSAOSamples {
		count = postMaxSSAOSamples
	}
	const goldenAngle = 2.39996322972865332 // pi * (3 - sqrt(5))
	for i := range count {
		t := (float64(i) + 0.5) / float64(count)
		// Cosine-weighted elevation in [0.15, 0.98] avoids grazing-angle self-occlusion.
		z := 0.15 + 0.83*t
		rXY := math.Sqrt(max(0, 1.0-z*z))
		theta := float64(i) * goldenAngle
		x := math.Cos(theta) * rXY
		y := math.Sin(theta) * rXY
		// Accelerating radial distribution puts more taps close to contact crevices.
		frac := float64(i) / float64(count)
		scale := 0.12 + 0.88*(frac*frac)
		out[i] = [4]float32{
			float32(x * scale),
			float32(y * scale),
			float32(z * scale),
			0,
		}
	}
	return out
}

// SSAOPassOptions configures [NewSSAOPass].
type SSAOPassOptions struct {
	Label        string
	Width        uint32
	Height       uint32
	ColorFormat  gpu.TextureFormat // intermediate color format: RGBA16Float (the default), RGBA8Unorm, RGBA8UnormSRGB, BGRA8Unorm or BGRA8UnormSRGB
	OutputFormat gpu.TextureFormat // destination format; defaults to dev.SurfaceFormat() or FormatRGBA8Unorm
	Retained     bool
	Config       SSAOConfig
}

// SSAOPass computes screen-space ambient occlusion from a 3D depth texture, optionally filters it with a depth-aware bilateral blur, and multiplies the resulting occlusion factor into a scene color texture.
type SSAOPass struct {
	cx           *core.Scope
	label        string
	width        uint32
	height       uint32
	colorFormat  gpu.TextureFormat
	outputFormat gpu.TextureFormat
	retained     bool
	cfg          SSAOConfig

	vb          *gpu.Buffer
	nearestSamp *gpu.Sampler
	linearSamp  *gpu.Sampler
	ssaoBuf     *gpu.Buffer
	blurBuf     *gpu.Buffer
	compBuf     *gpu.Buffer

	ssaoLayout *gpu.BindGroupLayout
	blurLayout *gpu.BindGroupLayout
	compLayout *gpu.BindGroupLayout

	ssaoPipe    *gpu.Pipeline
	blurPipe    *gpu.Pipeline
	compPipe    *gpu.Pipeline
	compOutPipe *gpu.Pipeline

	aoRawRT  *gpu.RenderTarget
	aoBlurRT *gpu.RenderTarget
	aoW      uint32
	aoH      uint32

	cachedSSAODepth *gpu.Texture
	cachedSSAOBG    *gpu.BindGroup
	cachedBlurDepth *gpu.Texture
	cachedBlurBG    *gpu.BindGroup
	cachedCompSrc   *gpu.Texture
	cachedCompAO    *gpu.Texture
	cachedCompDepth *gpu.Texture
	cachedCompBG    *gpu.BindGroup

	lastAO           *gpu.Texture
	pipeScope        *core.Scope
	trackedTargets   trackedResourceSet
	trackedBuffers   trackedResourceSet
	trackedPipelines trackedResourceSet
	closed           bool
}

// aoFormat is the format of the ambient occlusion textures of [SSAOPass] and [GTAOPass]. Every shader reads their red channel alone.
const aoFormat = gpu.FormatR8Unorm

// NewSSAOPass creates a scope-owned [SSAOPass] on dev.
func NewSSAOPass(cx *core.Scope, dev *gpu.Device, opts SSAOPassOptions) (*SSAOPass, error) {
	if err := postValidateSize(opts.Width, opts.Height); err != nil {
		return nil, err
	}
	if err := opts.Config.Validate(); err != nil {
		return nil, err
	}
	colorFmt, err := postResolveColorFormat(opts.ColorFormat)
	if err != nil {
		return nil, err
	}
	outFmt, err := postResolveOutputFormat(dev, opts.OutputFormat)
	if err != nil {
		return nil, err
	}
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	shaders, err := getPostSSAOShaders()
	if err != nil {
		return nil, err
	}

	label := opts.Label
	if label == "" {
		label = "render3d.ssao"
	}

	p := &SSAOPass{
		cx:           cx,
		label:        label,
		width:        opts.Width,
		height:       opts.Height,
		colorFormat:  colorFmt,
		outputFormat: outFmt,
		retained:     opts.Retained,
		cfg:          opts.Config.normalized(),
	}

	if p.vb, err = createPostFullscreenVB(cx, dev, opts.Retained); err != nil {
		_ = p.Close()
		return nil, err
	}
	p.trackedBuffers.add(cx, GPUResource{Label: label + ".vb", Kind: GPUResourceBuffer, Bytes: p.vb.Size(), Owner: "post_process"})
	if p.nearestSamp, err = dev.CreateSampler(cx, gpu.SamplerDesc{
		Label:        label + ".nearest",
		MinFilter:    gpu.FilterNearest,
		MagFilter:    gpu.FilterNearest,
		MipmapFilter: gpu.FilterNearest,
		AddressU:     gpu.AddressClampToEdge,
		AddressV:     gpu.AddressClampToEdge,
		AddressW:     gpu.AddressClampToEdge,
		Retained:     opts.Retained,
	}); err != nil {
		_ = p.Close()
		return nil, err
	}
	if p.linearSamp, err = dev.CreateSampler(cx, gpu.SamplerDesc{
		Label:        label + ".linear",
		MinFilter:    gpu.FilterLinear,
		MagFilter:    gpu.FilterLinear,
		MipmapFilter: gpu.FilterLinear,
		AddressU:     gpu.AddressClampToEdge,
		AddressV:     gpu.AddressClampToEdge,
		AddressW:     gpu.AddressClampToEdge,
		Retained:     opts.Retained,
	}); err != nil {
		_ = p.Close()
		return nil, err
	}
	if p.ssaoBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    label + ".u",
		Size:     postSSAOUniformSize,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Retained: opts.Retained,
	}); err != nil {
		_ = p.Close()
		return nil, err
	}
	p.trackedBuffers.add(cx, GPUResource{Label: label + ".u", Kind: GPUResourceBuffer, Bytes: p.ssaoBuf.Size(), Owner: "post_process"})
	if p.blurBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    label + ".blur.u",
		Size:     postSSAOBlurUniformSize,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Retained: opts.Retained,
	}); err != nil {
		_ = p.Close()
		return nil, err
	}
	p.trackedBuffers.add(cx, GPUResource{Label: label + ".blur.u", Kind: GPUResourceBuffer, Bytes: p.blurBuf.Size(), Owner: "post_process"})
	if p.compBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    label + ".comp.u",
		Size:     postSSAOCompUniformSize,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Retained: opts.Retained,
	}); err != nil {
		_ = p.Close()
		return nil, err
	}
	p.trackedBuffers.add(cx, GPUResource{Label: label + ".comp.u", Kind: GPUResourceBuffer, Bytes: p.compBuf.Size(), Owner: "post_process"})

	if err := p.buildPipelines(dev, shaders); err != nil {
		_ = p.Close()
		return nil, err
	}
	if err := p.allocTargets(dev); err != nil {
		_ = p.Close()
		return nil, err
	}
	return p, nil
}

func (p *SSAOPass) buildPipelines(dev *gpu.Device, shaders *postShaderCache) error {
	nextScope := childScope(p.cx)
	ssaoLayout, err := dev.CreateBindGroupLayoutDesc(nextScope, gpu.BindGroupLayoutDesc{
		Label: p.label + ".layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
	})
	if err != nil {
		disposeScope(nextScope)
		return err
	}
	blurLayout, err := dev.CreateBindGroupLayoutDesc(nextScope, gpu.BindGroupLayoutDesc{
		Label: p.label + ".blur.layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
	})
	if err != nil {
		_ = ssaoLayout.Close()
		disposeScope(nextScope)
		return err
	}
	compLayout, err := dev.CreateBindGroupLayoutDesc(nextScope, gpu.BindGroupLayoutDesc{
		Label: p.label + ".comp.layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			{Binding: 5, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
	})
	if err != nil {
		_ = postCloseAll(ssaoLayout, blurLayout)
		disposeScope(nextScope)
		return err
	}
	ssaoPipe, err := createPostPipeline(nextScope, dev, p.label+".pipe", shaders.ssao, "fs_ssao", ssaoLayout, aoFormat)
	if err != nil {
		_ = postCloseAll(ssaoLayout, blurLayout, compLayout)
		disposeScope(nextScope)
		return err
	}
	blurPipe, err := createPostPipeline(nextScope, dev, p.label+".blur.pipe", shaders.ssaoBlur, "fs_ssao_blur", blurLayout, aoFormat)
	if err != nil {
		_ = postCloseAll(ssaoPipe, ssaoLayout, blurLayout, compLayout)
		disposeScope(nextScope)
		return err
	}
	compPipe, err := createPostPipeline(nextScope, dev, p.label+".comp.pipe", shaders.ssaoComposite, "fs_ssao_composite", compLayout, p.colorFormat)
	if err != nil {
		_ = postCloseAll(ssaoPipe, blurPipe, ssaoLayout, blurLayout, compLayout)
		disposeScope(nextScope)
		return err
	}
	var compOutPipe *gpu.Pipeline
	if p.outputFormat != p.colorFormat {
		compOutPipe, err = createPostPipeline(nextScope, dev, p.label+".comp.out", shaders.ssaoComposite, "fs_ssao_composite", compLayout, p.outputFormat)
		if err != nil {
			_ = postCloseAll(ssaoPipe, blurPipe, compPipe, ssaoLayout, blurLayout, compLayout)
			disposeScope(nextScope)
			return err
		}
	}
	p.trackedPipelines.release()
	_ = postCloseAll(p.cachedSSAOBG, p.cachedBlurBG, p.cachedCompBG,
		p.ssaoPipe, p.blurPipe, p.compPipe, p.compOutPipe,
		p.ssaoLayout, p.blurLayout, p.compLayout)
	disposeScope(p.pipeScope)
	p.pipeScope = nextScope
	p.ssaoLayout = ssaoLayout
	p.blurLayout = blurLayout
	p.compLayout = compLayout
	p.ssaoPipe = ssaoPipe
	p.blurPipe = blurPipe
	p.compPipe = compPipe
	p.compOutPipe = compOutPipe
	p.trackedPipelines.addPipeline(nextScope, p.label+".pipe", "post_process")
	p.trackedPipelines.addPipeline(nextScope, p.label+".blur.pipe", "post_process")
	p.trackedPipelines.addPipeline(nextScope, p.label+".comp.pipe", "post_process")
	if compOutPipe != nil {
		p.trackedPipelines.addPipeline(nextScope, p.label+".comp.out", "post_process")
	}
	p.cachedSSAODepth = nil
	p.cachedSSAOBG = nil
	p.cachedBlurDepth = nil
	p.cachedBlurBG = nil
	p.cachedCompSrc = nil
	p.cachedCompAO = nil
	p.cachedCompDepth = nil
	p.cachedCompBG = nil
	return nil
}

func (p *SSAOPass) aoSize() (uint32, uint32) {
	if p.cfg.HalfRes {
		w := p.width / 2
		if w < 1 {
			w = 1
		}
		h := p.height / 2
		if h < 1 {
			h = 1
		}
		return w, h
	}
	return p.width, p.height
}

func (p *SSAOPass) allocTargets(dev *gpu.Device) error {
	aoW, aoH := p.aoSize()
	rawRT, err := dev.CreateRenderTarget(p.cx, gpu.RenderTargetDesc{
		Label:       p.label + ".raw",
		Width:       aoW,
		Height:      aoH,
		ColorFormat: aoFormat,
		Retained:    p.retained,
	})
	if err != nil {
		return err
	}
	blurRT, err := dev.CreateRenderTarget(p.cx, gpu.RenderTargetDesc{
		Label:       p.label + ".blur",
		Width:       aoW,
		Height:      aoH,
		ColorFormat: aoFormat,
		Retained:    p.retained,
	})
	if err != nil {
		_ = rawRT.Close()
		return err
	}
	_ = postCloseAll(p.cachedBlurBG, p.cachedCompBG, p.aoRawRT, p.aoBlurRT)
	p.trackedTargets.release()
	p.trackedTargets.addRenderTarget(p.cx, p.label+".raw", "post_target", aoW, aoH, aoFormat, gpu.FormatUndefined, 1)
	p.trackedTargets.addRenderTarget(p.cx, p.label+".blur", "post_target", aoW, aoH, aoFormat, gpu.FormatUndefined, 1)
	p.aoRawRT = rawRT
	p.aoBlurRT = blurRT
	p.aoW = aoW
	p.aoH = aoH
	p.cachedBlurDepth = nil
	p.cachedBlurBG = nil
	p.cachedCompSrc = nil
	p.cachedCompAO = nil
	p.cachedCompDepth = nil
	p.cachedCompBG = nil
	p.lastAO = rawRT.Color
	return nil
}

// Config returns the pass's current normalized [SSAOConfig].
func (p *SSAOPass) Config() SSAOConfig {
	if p == nil {
		return SSAOConfig{}
	}
	return p.cfg
}

// SetConfig validates and updates the SSAO parameters. Changing [SSAOConfig.HalfRes] takes effect on the next [SSAOPass.Resize], [SSAOPass.ComputeAO], or [SSAOPass.Apply].
func (p *SSAOPass) SetConfig(cfg SSAOConfig) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: ssao pass is not valid", ErrInvalidPostProcess)
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	p.cfg = cfg.normalized()
	return nil
}

// Width returns the configured target width in pixels.
func (p *SSAOPass) Width() uint32 {
	if p == nil {
		return 0
	}
	return p.width
}

// Height returns the configured target height in pixels.
func (p *SSAOPass) Height() uint32 {
	if p == nil {
		return 0
	}
	return p.height
}

// AOTexture returns the most recently computed ambient occlusion texture (blurred when BlurRadius > 0, raw otherwise), which holds it in its red channel.
func (p *SSAOPass) AOTexture() *gpu.Texture {
	if p == nil || p.closed {
		return nil
	}
	return p.lastAO
}

// Valid reports whether the pass is open and its GPU resources are live.
func (p *SSAOPass) Valid() bool {
	return p != nil && !p.closed &&
		p.vb.Valid() && p.aoRawRT.Valid() && p.aoBlurRT.Valid() &&
		p.ssaoPipe.Valid() && p.blurPipe.Valid() && p.compPipe.Valid() &&
		(p.compOutPipe == nil || p.compOutPipe.Valid())
}

func (p *SSAOPass) ensureLive(dev *gpu.Device) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: ssao pass is not valid", ErrInvalidPostProcess)
	}
	if p.Valid() {
		return nil
	}
	if !p.retained || !p.vb.Valid() || !p.aoRawRT.Valid() || !p.aoBlurRT.Valid() {
		return fmt.Errorf("%w: ssao pass is not valid", ErrInvalidPostProcess)
	}
	shaders, err := getPostSSAOShaders()
	if err != nil {
		return err
	}
	return p.buildPipelines(dev, shaders)
}

// Resize recreates the pass's offscreen AO targets for a new viewport size.
func (p *SSAOPass) Resize(dev *gpu.Device, width, height uint32) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: ssao pass is not valid", ErrInvalidPostProcess)
	}
	if err := postValidateSize(width, height); err != nil {
		return err
	}
	if dev == nil {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	aoW, aoH := p.aoSize()
	if p.width == width && p.height == height && p.aoW == aoW && p.aoH == aoH && p.aoRawRT.Valid() && p.aoBlurRT.Valid() {
		return nil
	}
	p.width, p.height = width, height
	return p.allocTargets(dev)
}

// ComputeAO evaluates the SSAO hemisphere pass (and optional bilateral blur) from depthTex and returns the resulting AO texture for inspection or custom compositing.
func (p *SSAOPass) ComputeAO(dev *gpu.Device, rec RenderPassRecorder, depthTex *gpu.Texture) (*gpu.Texture, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if err := p.ensureLive(dev); err != nil {
		return nil, err
	}
	if rec == nil {
		return nil, fmt.Errorf("%w: nil render pass recorder", ErrInvalidPostProcess)
	}
	if depthTex == nil || !depthTex.Valid() {
		return nil, fmt.Errorf("%w: invalid depth texture", ErrInvalidPostProcess)
	}
	if err := postCheckInputs(p.width, p.height, nil, depthTex, nil); err != nil {
		return nil, err
	}
	// HalfRes can change through SetConfig between frames. Recreate the AO
	// targets before encoding so the target dimensions and blur uniforms agree.
	aoW, aoH := p.aoSize()
	if p.aoW != aoW || p.aoH != aoH || !p.aoRawRT.Valid() || !p.aoBlurRT.Valid() {
		if err := p.allocTargets(dev); err != nil {
			return nil, err
		}
	}

	proj, invProj := p.cfg.resolveMatrices(p.width, p.height)
	kernel := buildSSAOKernel(p.cfg.SampleCount)

	var uData [postSSAOUniformSize]byte
	postPutMat4(uData[:], 0, proj)
	postPutMat4(uData[:], 64, invProj)
	postPutFloat32(uData[:], 128, p.cfg.Radius)
	postPutFloat32(uData[:], 132, p.cfg.Bias)
	postPutFloat32(uData[:], 136, p.cfg.Intensity)
	postPutFloat32(uData[:], 140, p.cfg.Power)
	postPutFloat32(uData[:], 144, 1.0/float32(aoW))
	postPutFloat32(uData[:], 148, 1.0/float32(aoH))
	var revZFlag float32
	if _, _, _, revZ := postClipPlanes(proj); revZ {
		revZFlag = 1
	}
	postPutFloat32(uData[:], 152, float32(p.cfg.SampleCount))
	postPutFloat32(uData[:], 156, revZFlag)
	for i := range postMaxSSAOSamples {
		base := 160 + i*16
		postPutFloat32(uData[:], base+0, kernel[i][0])
		postPutFloat32(uData[:], base+4, kernel[i][1])
		postPutFloat32(uData[:], base+8, kernel[i][2])
		postPutFloat32(uData[:], base+12, kernel[i][3])
	}
	dev.WriteBuffer(p.ssaoBuf, 0, uData[:])

	if p.cachedSSAODepth != depthTex || !p.cachedSSAOBG.Valid() {
		bg, err := dev.CreateBindGroupDesc(p.cx, gpu.BindGroupDesc{
			Label:  p.label + ".bg",
			Layout: p.ssaoLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: p.ssaoBuf, Size: postSSAOUniformSize},
				{Binding: 1, Texture: depthTex},
				{Binding: 2, Sampler: p.nearestSamp},
			},
		})
		if err != nil {
			return nil, err
		}
		_ = postCloseAll(p.cachedSSAOBG)
		p.cachedSSAODepth = depthTex
		p.cachedSSAOBG = bg
	}

	drawPostFullscreen(rec, p.label+".ao", p.aoRawRT.Color, p.ssaoPipe, p.cachedSSAOBG, p.vb)
	aoTex := p.aoRawRT.Color

	if p.cfg.BlurRadius > 0 && p.cfg.Intensity > 0 {
		aoW, aoH := p.aoSize()
		var bData [postSSAOBlurUniformSize]byte
		postPutMat4(bData[:], 0, invProj)
		postPutFloat32(bData[:], 64, 1.0/float32(aoW))
		postPutFloat32(bData[:], 68, 1.0/float32(aoH))
		postPutFloat32(bData[:], 72, float32(p.cfg.BlurRadius))
		postPutFloat32(bData[:], 76, p.cfg.DepthThreshold)
		dev.WriteBuffer(p.blurBuf, 0, bData[:])

		if p.cachedBlurDepth != depthTex || !p.cachedBlurBG.Valid() {
			bg, err := dev.CreateBindGroupDesc(p.cx, gpu.BindGroupDesc{
				Label:  p.label + ".blur.bg",
				Layout: p.blurLayout,
				Entries: []gpu.BindGroupEntry{
					{Binding: 0, Buffer: p.blurBuf, Size: postSSAOBlurUniformSize},
					{Binding: 1, Texture: p.aoRawRT.Color},
					{Binding: 2, Texture: depthTex},
					{Binding: 3, Sampler: p.nearestSamp},
				},
			})
			if err != nil {
				return nil, err
			}
			_ = postCloseAll(p.cachedBlurBG)
			p.cachedBlurDepth = depthTex
			p.cachedBlurBG = bg
		}
		drawPostFullscreen(rec, p.label+".blur", p.aoBlurRT.Color, p.blurPipe, p.cachedBlurBG, p.vb)
		aoTex = p.aoBlurRT.Color
	}

	p.lastAO = aoTex
	return aoTex, nil
}

// Apply computes SSAO from depthTex and multiplies it onto srcColor, writing to dstColor. A nil dstColor writes to the swapchain in OutputFormat, and a texture dstColor must be in ColorFormat or OutputFormat. Every texture must have the pass size and dstColor cannot also be an input; otherwise Apply returns an error wrapping [ErrInvalidPostProcess].
func (p *SSAOPass) Apply(dev *gpu.Device, rec RenderPassRecorder, srcColor, depthTex, dstColor *gpu.Texture) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: ssao pass is not valid", ErrInvalidPostProcess)
	}
	dstFmt, err := postDestFormat(dstColor, p.colorFormat, p.outputFormat)
	if err != nil {
		return err
	}
	return p.applyTo(dev, rec, srcColor, depthTex, dstColor, dstFmt)
}

func (p *SSAOPass) applyTo(dev *gpu.Device, rec RenderPassRecorder, srcColor, depthTex, dstColor *gpu.Texture, dstFmt gpu.TextureFormat) error {
	pushDebugGroup(rec, "render3d.post.ssao")
	defer popDebugGroup(rec)
	if p == nil || p.closed {
		return fmt.Errorf("%w: ssao pass is not valid", ErrInvalidPostProcess)
	}
	if srcColor == nil || !srcColor.Valid() {
		return fmt.Errorf("%w: invalid source color texture", ErrInvalidPostProcess)
	}
	if dstColor != nil && !dstColor.Valid() {
		return fmt.Errorf("%w: invalid destination texture", ErrInvalidPostProcess)
	}
	if err := postCheckInputs(p.width, p.height, srcColor, depthTex, dstColor); err != nil {
		return err
	}
	aoTex, err := p.ComputeAO(dev, rec, depthTex)
	if err != nil {
		return err
	}
	proj, invProj := p.cfg.resolveMatrices(p.width, p.height)
	var halfResFlag, revZFlag float32
	if p.cfg.HalfRes {
		halfResFlag = 1
	}
	if _, _, _, revZ := postClipPlanes(proj); revZ {
		revZFlag = 1
	}
	var cData [postSSAOCompUniformSize]byte
	postPutMat4(cData[:], 0, invProj)
	postPutFloat32(cData[:], 64, float32(p.aoW))
	postPutFloat32(cData[:], 68, float32(p.aoH))
	postPutFloat32(cData[:], 72, p.cfg.DepthThreshold)
	postPutFloat32(cData[:], 76, halfResFlag)
	postPutFloat32(cData[:], 80, revZFlag)
	dev.WriteBuffer(p.compBuf, 0, cData[:])

	if p.cachedCompSrc != srcColor || p.cachedCompAO != aoTex || p.cachedCompDepth != depthTex || !p.cachedCompBG.Valid() {
		bg, err := dev.CreateBindGroupDesc(p.cx, gpu.BindGroupDesc{
			Label:  p.label + ".comp.bg",
			Layout: p.compLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: p.compBuf, Size: postSSAOCompUniformSize},
				{Binding: 1, Texture: srcColor},
				{Binding: 2, Texture: aoTex},
				{Binding: 3, Texture: depthTex},
				{Binding: 4, Sampler: p.linearSamp},
				{Binding: 5, Sampler: p.nearestSamp},
			},
		})
		if err != nil {
			return err
		}
		_ = postCloseAll(p.cachedCompBG)
		p.cachedCompSrc = srcColor
		p.cachedCompAO = aoTex
		p.cachedCompDepth = depthTex
		p.cachedCompBG = bg
	}
	pipe := postPickPipeline(dstFmt, p.colorFormat, p.compPipe, p.compOutPipe)
	drawPostFullscreen(rec, p.label+".composite", dstColor, pipe, p.cachedCompBG, p.vb)
	return nil
}

// Close releases all GPU resources owned by p. It is safe to call on a nil receiver or more than once.
func (p *SSAOPass) Close() error {
	if p == nil || p.closed {
		return nil
	}
	p.closed = true
	p.trackedPipelines.release()
	p.trackedTargets.release()
	p.trackedBuffers.release()
	p.cachedSSAODepth = nil
	p.cachedBlurDepth = nil
	p.cachedCompSrc = nil
	p.cachedCompAO = nil
	p.cachedCompDepth = nil
	p.lastAO = nil
	err := postCloseAll(
		p.cachedSSAOBG, p.cachedBlurBG, p.cachedCompBG,
		p.aoRawRT, p.aoBlurRT,
		p.ssaoPipe, p.blurPipe, p.compPipe, p.compOutPipe,
		p.ssaoLayout, p.blurLayout, p.compLayout,
		p.ssaoBuf, p.blurBuf, p.compBuf,
		p.nearestSamp, p.linearSamp, p.vb,
	)
	disposeScope(p.pipeScope)
	p.pipeScope = nil
	return err
}

// ============================================================================
// Depth of Field
// ============================================================================

// DepthOfFieldConfig tunes depth-aware disc bokeh Depth of Field.
type DepthOfFieldConfig struct {
	// FocusDistance is the view-space distance from the camera that renders sharpest (> 0). Default: 5.0.
	FocusDistance float32
	// FocusRange is the half-width around FocusDistance over which the Circle of Confusion ramps from 0 (in focus) to 1 (maximum blur). Must be > 0. Default: 2.0.
	FocusRange float32
	// MaxBlurRadius is the maximum bokeh disc radius in pixels at CoC = 1 (>= 0). 0 leaves the scene unchanged. Default: 6.0.
	MaxBlurRadius float32
	// Near and Far are the camera clip planes used to linearize [0, 1] depth values: Near < Far, and Near > 0 for a perspective projection. They must match the projection that wrote the depth buffer; [DepthOfFieldConfigFromCamera] and [PostStack3D.SetCamera] read them from the camera's projection matrix.
	Near float32
	Far  float32
	// Orthographic selects linear orthographic depth reconstruction instead of perspective.
	Orthographic bool
	// ReversedZ indicates that the depth buffer stores reversed [1, 0] depth (near -> 1, far -> 0).
	ReversedZ bool
	// LensBlur, when > 0, replaces the focus ramp with a thin lens: a surface at view depth d blurs by LensBlur * |d - FocusDistance| / d of the target height, so LensBlur is the blur radius of a subject at infinity as a fraction of the frame height. FocusRange and MaxBlurRadius are then unused, and the radius is capped at LensBlur (reached at half of FocusDistance in front of it). Must be finite and >= 0. Default: 0.
	LensBlur float32
}

// blurRadius returns the bokeh radius in pixels at CoC = 1 for a target height pixels tall.
func (c DepthOfFieldConfig) blurRadius(height uint32) float32 {
	if c.LensBlur > 0 {
		return postDoFLensCap * c.LensBlur * float32(height)
	}
	return c.MaxBlurRadius
}

// DefaultDepthOfFieldConfig returns balanced defaults for 3D Depth of Field.
func DefaultDepthOfFieldConfig() DepthOfFieldConfig {
	return DepthOfFieldConfig{
		FocusDistance: 5.0,
		FocusRange:    2.0,
		MaxBlurRadius: 6.0,
		Near:          0.1,
		Far:           100.0,
	}
}

// DepthOfFieldConfigFromCamera initializes a [DepthOfFieldConfig] with the clip planes and projection kind of cam's projection matrix, so a projection whose fields [scene3d.Projection.Matrix] fills in with defaults still linearizes depth correctly.
func DepthOfFieldConfigFromCamera(cam *scene3d.Camera, focusDistance, focusRange, maxBlurRadius float32) DepthOfFieldConfig {
	cfg := DefaultDepthOfFieldConfig()
	cfg.FocusDistance = focusDistance
	cfg.FocusRange = focusRange
	cfg.MaxBlurRadius = maxBlurRadius
	if cam != nil {
		cfg.Near, cfg.Far, cfg.Orthographic, cfg.ReversedZ = postClipPlanes(cam.ProjMatrix())
	}
	return cfg
}

// Validate checks that every field of c is finite and within its valid range. Every error wraps [ErrInvalidPostProcess].
func (c DepthOfFieldConfig) Validate() error {
	if !finite(c.FocusDistance) || c.FocusDistance <= 0 {
		return fmt.Errorf("%w: dof FocusDistance %v must be finite and > 0", ErrInvalidPostProcess, c.FocusDistance)
	}
	if !finite(c.FocusRange) || c.FocusRange <= 0 {
		return fmt.Errorf("%w: dof FocusRange %v must be finite and > 0", ErrInvalidPostProcess, c.FocusRange)
	}
	if !finite(c.MaxBlurRadius) || c.MaxBlurRadius < 0 {
		return fmt.Errorf("%w: dof MaxBlurRadius %v must be finite and >= 0", ErrInvalidPostProcess, c.MaxBlurRadius)
	}
	if !finite(c.LensBlur) || c.LensBlur < 0 {
		return fmt.Errorf("%w: dof LensBlur %v must be finite and >= 0", ErrInvalidPostProcess, c.LensBlur)
	}
	if !finite(c.Near) || !finite(c.Far) || c.Far <= c.Near {
		return fmt.Errorf("%w: dof requires Near < Far (got Near=%v, Far=%v)", ErrInvalidPostProcess, c.Near, c.Far)
	}
	if !c.Orthographic && c.Near <= 0 {
		return fmt.Errorf("%w: perspective dof requires Near > 0 (got %v)", ErrInvalidPostProcess, c.Near)
	}
	return nil
}

// buildDoFDiscTaps returns 18 deterministic 2-ring disc bokeh offsets: 6 taps on the inner ring (r = 0.45) and 12 taps on the outer ring (r = 0.95).
func buildDoFDiscTaps() [postDoFTapCount][4]float32 {
	var taps [postDoFTapCount][4]float32
	idx := 0
	const innerR = 0.45
	for i := range 6 {
		a := float64(i) * (2.0 * math.Pi / 6.0)
		taps[idx] = [4]float32{
			float32(math.Cos(a) * innerR),
			float32(math.Sin(a) * innerR),
			innerR,
			0,
		}
		idx++
	}
	const outerR = 0.95
	for i := range 12 {
		a := (float64(i) + 0.5) * (2.0 * math.Pi / 12.0)
		taps[idx] = [4]float32{
			float32(math.Cos(a) * outerR),
			float32(math.Sin(a) * outerR),
			outerR,
			0,
		}
		idx++
	}
	return taps
}

// DepthOfFieldPassOptions configures [NewDepthOfFieldPass].
type DepthOfFieldPassOptions struct {
	Label        string
	Width        uint32
	Height       uint32
	ColorFormat  gpu.TextureFormat // intermediate color/CoC format: RGBA16Float (the default), RGBA8Unorm, RGBA8UnormSRGB, BGRA8Unorm or BGRA8UnormSRGB
	OutputFormat gpu.TextureFormat // destination format; defaults to dev.SurfaceFormat() or FormatRGBA8Unorm
	Retained     bool
	Config       DepthOfFieldConfig
}

// DepthOfFieldPass computes per-pixel signed Circle of Confusion from depth and gathers a depth-aware disc bokeh blur that keeps in-focus silhouettes sharp.
type DepthOfFieldPass struct {
	cx           *core.Scope
	label        string
	width        uint32
	height       uint32
	colorFormat  gpu.TextureFormat
	outputFormat gpu.TextureFormat
	retained     bool
	cfg          DepthOfFieldConfig

	vb          *gpu.Buffer
	linearSamp  *gpu.Sampler
	nearestSamp *gpu.Sampler
	cocBuf      *gpu.Buffer
	bokehBuf    *gpu.Buffer

	cocLayout   *gpu.BindGroupLayout
	bokehLayout *gpu.BindGroupLayout

	cocPipe      *gpu.Pipeline
	bokehPipe    *gpu.Pipeline
	bokehOutPipe *gpu.Pipeline

	cocRT *gpu.RenderTarget

	cachedCoCSrc   *gpu.Texture
	cachedCoCDepth *gpu.Texture
	cachedCoCBG    *gpu.BindGroup
	cachedBokehSrc *gpu.Texture
	cachedBokehBG  *gpu.BindGroup

	pipeScope        *core.Scope
	trackedTargets   trackedResourceSet
	trackedBuffers   trackedResourceSet
	trackedPipelines trackedResourceSet

	closed bool
}

// NewDepthOfFieldPass creates a scope-owned [DepthOfFieldPass] on dev.
func NewDepthOfFieldPass(cx *core.Scope, dev *gpu.Device, opts DepthOfFieldPassOptions) (*DepthOfFieldPass, error) {
	if err := postValidateSize(opts.Width, opts.Height); err != nil {
		return nil, err
	}
	if err := opts.Config.Validate(); err != nil {
		return nil, err
	}
	colorFmt, err := postResolveColorFormat(opts.ColorFormat)
	if err != nil {
		return nil, err
	}
	outFmt, err := postResolveOutputFormat(dev, opts.OutputFormat)
	if err != nil {
		return nil, err
	}
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	shaders, err := getPostDoFShaders()
	if err != nil {
		return nil, err
	}

	label := opts.Label
	if label == "" {
		label = "render3d.dof"
	}

	p := &DepthOfFieldPass{
		cx:           cx,
		label:        label,
		width:        opts.Width,
		height:       opts.Height,
		colorFormat:  colorFmt,
		outputFormat: outFmt,
		retained:     opts.Retained,
		cfg:          opts.Config,
	}

	if p.vb, err = createPostFullscreenVB(cx, dev, opts.Retained); err != nil {
		_ = p.Close()
		return nil, err
	}
	p.trackedBuffers.add(cx, GPUResource{Label: label + ".vb", Kind: GPUResourceBuffer, Bytes: p.vb.Size(), Owner: "post_process"})
	if p.linearSamp, err = dev.CreateSampler(cx, gpu.SamplerDesc{
		Label:        label + ".linear",
		MinFilter:    gpu.FilterLinear,
		MagFilter:    gpu.FilterLinear,
		MipmapFilter: gpu.FilterLinear,
		AddressU:     gpu.AddressClampToEdge,
		AddressV:     gpu.AddressClampToEdge,
		AddressW:     gpu.AddressClampToEdge,
		Retained:     opts.Retained,
	}); err != nil {
		_ = p.Close()
		return nil, err
	}
	if p.nearestSamp, err = dev.CreateSampler(cx, gpu.SamplerDesc{
		Label:        label + ".nearest",
		MinFilter:    gpu.FilterNearest,
		MagFilter:    gpu.FilterNearest,
		MipmapFilter: gpu.FilterNearest,
		AddressU:     gpu.AddressClampToEdge,
		AddressV:     gpu.AddressClampToEdge,
		AddressW:     gpu.AddressClampToEdge,
		Retained:     opts.Retained,
	}); err != nil {
		_ = p.Close()
		return nil, err
	}
	if p.cocBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    label + ".coc.u",
		Size:     postDoFCoCUniformSize,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Retained: opts.Retained,
	}); err != nil {
		_ = p.Close()
		return nil, err
	}
	p.trackedBuffers.add(cx, GPUResource{Label: label + ".coc.u", Kind: GPUResourceBuffer, Bytes: p.cocBuf.Size(), Owner: "post_process"})
	if p.bokehBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    label + ".bokeh.u",
		Size:     postDoFBokehUniformSize,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Retained: opts.Retained,
	}); err != nil {
		_ = p.Close()
		return nil, err
	}
	p.trackedBuffers.add(cx, GPUResource{Label: label + ".bokeh.u", Kind: GPUResourceBuffer, Bytes: p.bokehBuf.Size(), Owner: "post_process"})

	if err := p.buildPipelines(dev, shaders); err != nil {
		_ = p.Close()
		return nil, err
	}
	if err := p.allocTargets(dev); err != nil {
		_ = p.Close()
		return nil, err
	}
	return p, nil
}

func (p *DepthOfFieldPass) buildPipelines(dev *gpu.Device, shaders *postShaderCache) error {
	nextScope := childScope(p.cx)
	cocLayout, err := dev.CreateBindGroupLayoutDesc(nextScope, gpu.BindGroupLayoutDesc{
		Label: p.label + ".coc.layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
	})
	if err != nil {
		disposeScope(nextScope)
		return err
	}
	bokehLayout, err := dev.CreateBindGroupLayoutDesc(nextScope, gpu.BindGroupLayoutDesc{
		Label: p.label + ".bokeh.layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
	})
	if err != nil {
		_ = cocLayout.Close()
		disposeScope(nextScope)
		return err
	}
	cocPipe, err := createPostPipeline(nextScope, dev, p.label+".coc.pipe", shaders.dofCoC, "fs_dof_coc", cocLayout, p.colorFormat)
	if err != nil {
		_ = postCloseAll(cocLayout, bokehLayout)
		disposeScope(nextScope)
		return err
	}
	bokehPipe, err := createPostPipeline(nextScope, dev, p.label+".bokeh.pipe", shaders.dofBokeh, "fs_dof_bokeh", bokehLayout, p.colorFormat)
	if err != nil {
		_ = postCloseAll(cocPipe, cocLayout, bokehLayout)
		disposeScope(nextScope)
		return err
	}
	var bokehOutPipe *gpu.Pipeline
	if p.outputFormat != p.colorFormat {
		bokehOutPipe, err = createPostPipeline(nextScope, dev, p.label+".bokeh.out", shaders.dofBokeh, "fs_dof_bokeh", bokehLayout, p.outputFormat)
		if err != nil {
			_ = postCloseAll(cocPipe, bokehPipe, cocLayout, bokehLayout)
			disposeScope(nextScope)
			return err
		}
	}
	p.trackedPipelines.release()
	_ = postCloseAll(p.cachedCoCBG, p.cachedBokehBG,
		p.cocPipe, p.bokehPipe, p.bokehOutPipe,
		p.cocLayout, p.bokehLayout)
	disposeScope(p.pipeScope)
	p.pipeScope = nextScope
	p.cocLayout = cocLayout
	p.bokehLayout = bokehLayout
	p.cocPipe = cocPipe
	p.bokehPipe = bokehPipe
	p.bokehOutPipe = bokehOutPipe
	p.trackedPipelines.addPipeline(nextScope, p.label+".coc.pipe", "post_process")
	p.trackedPipelines.addPipeline(nextScope, p.label+".bokeh.pipe", "post_process")
	if bokehOutPipe != nil {
		p.trackedPipelines.addPipeline(nextScope, p.label+".bokeh.out", "post_process")
	}
	p.cachedCoCSrc = nil
	p.cachedCoCDepth = nil
	p.cachedCoCBG = nil
	p.cachedBokehSrc = nil
	p.cachedBokehBG = nil
	return nil
}

func (p *DepthOfFieldPass) allocTargets(dev *gpu.Device) error {
	rt, err := dev.CreateRenderTarget(p.cx, gpu.RenderTargetDesc{
		Label:       p.label + ".coc",
		Width:       p.width,
		Height:      p.height,
		ColorFormat: p.colorFormat,
		Retained:    p.retained,
	})
	if err != nil {
		return err
	}
	_ = postCloseAll(p.cachedBokehBG, p.cocRT)
	p.trackedTargets.release()
	p.trackedTargets.addRenderTarget(p.cx, p.label+".coc", "post_target", p.width, p.height, p.colorFormat, gpu.FormatUndefined, 1)
	p.cocRT = rt
	p.cachedBokehSrc = nil
	p.cachedBokehBG = nil
	return nil
}

// Config returns the pass's current [DepthOfFieldConfig].
func (p *DepthOfFieldPass) Config() DepthOfFieldConfig {
	if p == nil {
		return DepthOfFieldConfig{}
	}
	return p.cfg
}

// SetConfig validates and updates the Depth of Field parameters.
func (p *DepthOfFieldPass) SetConfig(cfg DepthOfFieldConfig) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: dof pass is not valid", ErrInvalidPostProcess)
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	p.cfg = cfg
	return nil
}

// Width returns the configured target width in pixels.
func (p *DepthOfFieldPass) Width() uint32 {
	if p == nil {
		return 0
	}
	return p.width
}

// Height returns the configured target height in pixels.
func (p *DepthOfFieldPass) Height() uint32 {
	if p == nil {
		return 0
	}
	return p.height
}

// Valid reports whether the pass is open and its GPU resources are live.
func (p *DepthOfFieldPass) Valid() bool {
	return p != nil && !p.closed &&
		p.vb.Valid() && p.cocRT.Valid() &&
		p.cocPipe.Valid() && p.bokehPipe.Valid() &&
		(p.bokehOutPipe == nil || p.bokehOutPipe.Valid())
}

func (p *DepthOfFieldPass) ensureLive(dev *gpu.Device) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: dof pass is not valid", ErrInvalidPostProcess)
	}
	if p.Valid() {
		return nil
	}
	if !p.retained || !p.vb.Valid() || !p.cocRT.Valid() {
		return fmt.Errorf("%w: dof pass is not valid", ErrInvalidPostProcess)
	}
	shaders, err := getPostDoFShaders()
	if err != nil {
		return err
	}
	return p.buildPipelines(dev, shaders)
}

// Resize recreates the pass's offscreen CoC target for a new viewport size.
func (p *DepthOfFieldPass) Resize(dev *gpu.Device, width, height uint32) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: dof pass is not valid", ErrInvalidPostProcess)
	}
	if err := postValidateSize(width, height); err != nil {
		return err
	}
	if dev == nil {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if p.width == width && p.height == height && p.cocRT.Valid() {
		return nil
	}
	p.width, p.height = width, height
	return p.allocTargets(dev)
}

// Apply runs the CoC prepass and depth-aware disc bokeh gather from srcColor and depthTex into dstColor. A nil dstColor writes to the swapchain in OutputFormat, and a texture dstColor must be in ColorFormat or OutputFormat. Every texture must have the pass size and dstColor cannot also be an input; otherwise Apply returns an error wrapping [ErrInvalidPostProcess].
func (p *DepthOfFieldPass) Apply(dev *gpu.Device, rec RenderPassRecorder, srcColor, depthTex, dstColor *gpu.Texture) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: dof pass is not valid", ErrInvalidPostProcess)
	}
	dstFmt, err := postDestFormat(dstColor, p.colorFormat, p.outputFormat)
	if err != nil {
		return err
	}
	return p.applyTo(dev, rec, srcColor, depthTex, dstColor, dstFmt)
}

func (p *DepthOfFieldPass) applyTo(dev *gpu.Device, rec RenderPassRecorder, srcColor, depthTex, dstColor *gpu.Texture, dstFmt gpu.TextureFormat) error {
	pushDebugGroup(rec, "render3d.post.dof")
	defer popDebugGroup(rec)
	if dev == nil {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if err := p.ensureLive(dev); err != nil {
		return err
	}
	if rec == nil {
		return fmt.Errorf("%w: nil render pass recorder", ErrInvalidPostProcess)
	}
	if srcColor == nil || !srcColor.Valid() {
		return fmt.Errorf("%w: invalid source color texture", ErrInvalidPostProcess)
	}
	if depthTex == nil || !depthTex.Valid() {
		return fmt.Errorf("%w: invalid depth texture", ErrInvalidPostProcess)
	}
	if dstColor != nil && !dstColor.Valid() {
		return fmt.Errorf("%w: invalid destination texture", ErrInvalidPostProcess)
	}
	if err := postCheckInputs(p.width, p.height, srcColor, depthTex, dstColor); err != nil {
		return err
	}

	var cocData [postDoFCoCUniformSize]byte
	postPutFloat32(cocData[:], 0, p.cfg.FocusDistance)
	postPutFloat32(cocData[:], 4, p.cfg.FocusRange)
	postPutFloat32(cocData[:], 8, p.cfg.Near)
	postPutFloat32(cocData[:], 12, p.cfg.Far)
	if p.cfg.Orthographic {
		postPutFloat32(cocData[:], 16, 1)
	}
	if p.cfg.ReversedZ {
		postPutFloat32(cocData[:], 20, 1)
	}
	if p.cfg.LensBlur > 0 {
		postPutFloat32(cocData[:], 24, 1)
	}
	dev.WriteBuffer(p.cocBuf, 0, cocData[:])

	var bokehData [postDoFBokehUniformSize]byte
	postPutFloat32(bokehData[:], 0, 1.0/float32(p.width))
	postPutFloat32(bokehData[:], 4, 1.0/float32(p.height))
	postPutFloat32(bokehData[:], 8, p.cfg.blurRadius(p.height))
	postPutFloat32(bokehData[:], 12, 0)
	taps := buildDoFDiscTaps()
	for i := range postDoFTapCount {
		base := 16 + i*16
		postPutFloat32(bokehData[:], base+0, taps[i][0])
		postPutFloat32(bokehData[:], base+4, taps[i][1])
		postPutFloat32(bokehData[:], base+8, taps[i][2])
		postPutFloat32(bokehData[:], base+12, taps[i][3])
	}
	dev.WriteBuffer(p.bokehBuf, 0, bokehData[:])

	if p.cachedCoCSrc != srcColor || p.cachedCoCDepth != depthTex || !p.cachedCoCBG.Valid() {
		bg, err := dev.CreateBindGroupDesc(p.cx, gpu.BindGroupDesc{
			Label:  p.label + ".coc.bg",
			Layout: p.cocLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: p.cocBuf, Size: postDoFCoCUniformSize},
				{Binding: 1, Texture: srcColor},
				{Binding: 2, Texture: depthTex},
				{Binding: 3, Sampler: p.linearSamp},
				{Binding: 4, Sampler: p.nearestSamp},
			},
		})
		if err != nil {
			return err
		}
		_ = postCloseAll(p.cachedCoCBG)
		p.cachedCoCSrc = srcColor
		p.cachedCoCDepth = depthTex
		p.cachedCoCBG = bg
	}
	if p.cachedBokehSrc != srcColor || !p.cachedBokehBG.Valid() {
		bg, err := dev.CreateBindGroupDesc(p.cx, gpu.BindGroupDesc{
			Label:  p.label + ".bokeh.bg",
			Layout: p.bokehLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: p.bokehBuf, Size: postDoFBokehUniformSize},
				{Binding: 1, Texture: srcColor},
				{Binding: 2, Texture: p.cocRT.Color},
				{Binding: 3, Sampler: p.linearSamp},
			},
		})
		if err != nil {
			return err
		}
		_ = postCloseAll(p.cachedBokehBG)
		p.cachedBokehSrc = srcColor
		p.cachedBokehBG = bg
	}

	// 1. CoC prepass -> cocRT.
	drawPostFullscreen(rec, p.label+".coc", p.cocRT.Color, p.cocPipe, p.cachedCoCBG, p.vb)

	// 2. Depth-aware disc bokeh gather -> dstColor (or swapchain).
	pipe := postPickPipeline(dstFmt, p.colorFormat, p.bokehPipe, p.bokehOutPipe)
	drawPostFullscreen(rec, p.label+".bokeh", dstColor, pipe, p.cachedBokehBG, p.vb)
	return nil
}

// Close releases all GPU resources owned by p. It is safe to call on a nil receiver or more than once.
func (p *DepthOfFieldPass) Close() error {
	if p == nil || p.closed {
		return nil
	}
	p.closed = true
	p.trackedPipelines.release()
	p.trackedTargets.release()
	p.trackedBuffers.release()
	p.cachedCoCSrc = nil
	p.cachedCoCDepth = nil
	p.cachedBokehSrc = nil
	err := postCloseAll(
		p.cachedCoCBG, p.cachedBokehBG,
		p.cocRT,
		p.cocPipe, p.bokehPipe, p.bokehOutPipe,
		p.cocLayout, p.bokehLayout,
		p.cocBuf, p.bokehBuf,
		p.linearSamp, p.nearestSamp, p.vb,
	)
	disposeScope(p.pipeScope)
	p.pipeScope = nil
	return err
}

// ============================================================================
// Composable PostStack3D
// ============================================================================

// PostStack3DOptions configures [NewPostStack3D].
type PostStack3DOptions struct {
	Label string
	// Width and Height of the offscreen 3D scene and post-processing targets (must be > 0).
	Width  uint32
	Height uint32
	// ColorFormat is the scene and intermediate ping-pong color format: [gpu.FormatRGBA16Float] (the default, preserving HDR highlights for Bloom), [gpu.FormatRGBA8Unorm], [gpu.FormatRGBA8UnormSRGB], [gpu.FormatBGRA8Unorm] or [gpu.FormatBGRA8UnormSRGB]. Any other format returns an error wrapping [ErrInvalidPostProcess].
	ColorFormat gpu.TextureFormat
	// DepthFormat is the scene render target's depth format. Defaults to [gpu.FormatDepth32Float] when zero.
	DepthFormat gpu.TextureFormat
	// OutputFormat is the swapchain format the final stage writes when dstColor is nil. A non-nil dstColor may be in OutputFormat or ColorFormat. Defaults to dev.SurfaceFormat() (or [gpu.FormatRGBA8Unorm]) when zero.
	OutputFormat gpu.TextureFormat
	// Retained opts offscreen targets, buffers, and samplers into automatic recreation after device loss.
	Retained bool

	// EnableSSAO enables the SSAO pass (stage 1). When false and SSAO is zero, DefaultSSAOConfig is prepared for later enabling.
	EnableSSAO bool
	SSAO       SSAOConfig
	// EnableSSR enables the Screen-Space Reflections pass (stage 2). When false and SSR is zero, DefaultSSRConfig is prepared for later enabling.
	EnableSSR bool
	SSR       SSRConfig
	// EnableDoF enables the Depth of Field pass (stage 3).
	EnableDoF bool
	DoF       DepthOfFieldConfig
	// EnableBloom enables the Bloom pass (stage 4).
	EnableBloom bool
	Bloom       BloomConfig
	// EnableAnime enables the Colored-Pencil / Cel-Ink + 1980s Rostrum Film Halation pass (stage 5). When false and Anime is zero, DefaultAnimePostConfig is prepared for later enabling without allocating offscreen targets until enabled.
	EnableAnime bool
	Anime       AnimePostConfig
}

// PostStack3D composes SSAO, Screen-Space Reflections (SSR), Depth of Field, Bloom, and Anime Ink / Rostrum Film Halation over an offscreen 3D color+depth render target, routing enabled passes cleanly through ping-pong offscreen targets and writing the final result to the swapchain or a chosen destination texture.
//
// Execution order is fixed to SSAO -> SSR -> Depth of Field -> Bloom -> Anime so ambient occlusion darkens crevices before screen-space reflections march against the sharp scene and depth buffers, bokeh blurs direct and reflected geometry together, HDR highlights bloom after optical blur, and stylized colored-pencil / cel-ink outlines plus 1980s rostrum film halation finish the frame. All passes use portable fragment-only WGSL compatible with both full and compute-free (WebGL 2 / OpenGL ES 3.0) NSGo GPU profiles.
type PostStack3D struct {
	cx           *core.Scope
	label        string
	width        uint32
	height       uint32
	colorFormat  gpu.TextureFormat
	depthFormat  gpu.TextureFormat
	outputFormat gpu.TextureFormat
	retained     bool

	enableSSAO  bool
	enableSSR   bool
	enableDoF   bool
	enableBloom bool
	enableAnime bool

	ssao          *SSAOPass
	ssr           *SSRPass
	ssrNormalTex  *gpu.Texture
	dof           *DepthOfFieldPass
	bloom         *BloomPass
	anime         *AnimePostPass
	animeGBufTex  *gpu.Texture
	animeDepthTex *gpu.Texture

	sceneRT *gpu.RenderTarget
	pingRT  *gpu.RenderTarget
	pongRT  *gpu.RenderTarget

	vb          *gpu.Buffer
	linearSamp  *gpu.Sampler
	blitLayout  *gpu.BindGroupLayout
	blitPipe    *gpu.Pipeline
	blitOutPipe *gpu.Pipeline

	cachedBlitSrc *gpu.Texture
	cachedBlitBG  *gpu.BindGroup

	gpuTimer         *GPUTimer
	timedRec         timedPassRecorder
	capture          *FrameCapture
	pipeScope        *core.Scope
	trackedTargets   trackedResourceSet
	trackedBuffers   trackedResourceSet
	trackedPipelines trackedResourceSet

	closed bool
}

// SetFrameCapture attaches an optional [FrameCapture] so [PostStack3D.Apply] and [PostStack3D.ApplyScene] record each active post-processing pass ("post.ssao", "post.ssr", "post.dof", "post.bloom", "post.anime", or "post.blit") and its full-screen draw into fc when armed.
func (s *PostStack3D) SetFrameCapture(fc *FrameCapture) {
	if s == nil {
		return
	}
	s.capture = fc
}

// FrameCapture returns the [FrameCapture] attached via [PostStack3D.SetFrameCapture], or nil.
func (s *PostStack3D) FrameCapture() *FrameCapture {
	if s == nil {
		return nil
	}
	return s.capture
}

// SetGPUTimer attaches an optional [GPUTimer] so [PostStack3D.Apply] and [PostStack3D.ApplyScene] automatically label each enabled post-processing pass ("post.ssao", "post.ssr", "post.dof", "post.bloom", "post.anime", or "post.blit"). Passing nil disables GPU timing on the stack.
func (s *PostStack3D) SetGPUTimer(t *GPUTimer) {
	if s == nil {
		return
	}
	s.gpuTimer = t
}

// GPUTimer returns the [GPUTimer] attached via [PostStack3D.SetGPUTimer], or nil.
func (s *PostStack3D) GPUTimer() *GPUTimer {
	if s == nil {
		return nil
	}
	return s.gpuTimer
}

// BeginFrame resets per-frame dynamic uniform ring cursors and drains deferred GPU retirements on the stack's passes (such as mip-chain [BloomPass]).
func (s *PostStack3D) BeginFrame() {
	if s == nil || s.closed {
		return
	}
	if s.bloom != nil {
		s.bloom.BeginFrame()
	}
}

// NewPostStack3D creates a scope-owned composable 3D post-processing stack on dev.
func NewPostStack3D(cx *core.Scope, dev *gpu.Device, opts PostStack3DOptions) (*PostStack3D, error) {
	if err := postValidateSize(opts.Width, opts.Height); err != nil {
		return nil, err
	}
	colorFmt, err := postResolveColorFormat(opts.ColorFormat)
	if err != nil {
		return nil, err
	}
	depthFmt, err := postResolveDepthFormat(opts.DepthFormat)
	if err != nil {
		return nil, err
	}
	outFmt, err := postResolveOutputFormat(dev, opts.OutputFormat)
	if err != nil {
		return nil, err
	}

	ssaoCfg := opts.SSAO
	if !opts.EnableSSAO && ssaoCfg == (SSAOConfig{}) {
		ssaoCfg = DefaultSSAOConfig()
	}
	if err := ssaoCfg.Validate(); err != nil {
		return nil, err
	}
	ssrCfg := opts.SSR
	if !opts.EnableSSR && ssrCfg == (SSRConfig{}) {
		ssrCfg = DefaultSSRConfig()
	}
	if err := ssrCfg.Validate(); err != nil {
		return nil, err
	}
	dofCfg := opts.DoF
	if !opts.EnableDoF && dofCfg == (DepthOfFieldConfig{}) {
		dofCfg = DefaultDepthOfFieldConfig()
	}
	if err := dofCfg.Validate(); err != nil {
		return nil, err
	}
	bloomCfg := opts.Bloom
	if !opts.EnableBloom && bloomCfg == (BloomConfig{}) {
		bloomCfg = DefaultBloomConfig()
	}
	if err := bloomCfg.Validate(); err != nil {
		return nil, err
	}
	animeCfg := opts.Anime
	if !opts.EnableAnime && animeCfg == (AnimePostConfig{}) {
		animeCfg = DefaultAnimePostConfig()
	}
	if err := animeCfg.Validate(); err != nil {
		return nil, err
	}

	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	shaders, err := getPostBlitShaders()
	if err != nil {
		return nil, err
	}

	label := opts.Label
	if label == "" {
		label = "render3d.post"
	}

	s := &PostStack3D{
		cx:           cx,
		label:        label,
		width:        opts.Width,
		height:       opts.Height,
		colorFormat:  colorFmt,
		depthFormat:  depthFmt,
		outputFormat: outFmt,
		retained:     opts.Retained,
		enableSSAO:   opts.EnableSSAO,
		enableSSR:    opts.EnableSSR,
		enableDoF:    opts.EnableDoF,
		enableBloom:  opts.EnableBloom,
		enableAnime:  opts.EnableAnime,
	}

	if s.ssao, err = NewSSAOPass(cx, dev, SSAOPassOptions{
		Label:        label + ".ssao",
		Width:        opts.Width,
		Height:       opts.Height,
		ColorFormat:  colorFmt,
		OutputFormat: outFmt,
		Retained:     opts.Retained,
		Config:       ssaoCfg,
	}); err != nil {
		_ = s.Close()
		return nil, err
	}
	if s.ssr, err = NewSSRPass(cx, dev, SSRPassOptions{
		Label:        label + ".ssr",
		Width:        opts.Width,
		Height:       opts.Height,
		ColorFormat:  colorFmt,
		OutputFormat: outFmt,
		Retained:     opts.Retained,
		Config:       ssrCfg,
	}); err != nil {
		_ = s.Close()
		return nil, err
	}
	if s.dof, err = NewDepthOfFieldPass(cx, dev, DepthOfFieldPassOptions{
		Label:        label + ".dof",
		Width:        opts.Width,
		Height:       opts.Height,
		ColorFormat:  colorFmt,
		OutputFormat: outFmt,
		Retained:     opts.Retained,
		Config:       dofCfg,
	}); err != nil {
		_ = s.Close()
		return nil, err
	}
	if s.bloom, err = NewBloomPass(cx, dev, BloomPassOptions{
		Label:        label + ".bloom",
		Width:        opts.Width,
		Height:       opts.Height,
		ColorFormat:  colorFmt,
		OutputFormat: outFmt,
		Retained:     opts.Retained,
		Config:       bloomCfg,
	}); err != nil {
		_ = s.Close()
		return nil, err
	}
	if s.anime, err = newAnimePostPass(cx, dev, AnimePostPassOptions{
		Label:        label + ".anime",
		Width:        opts.Width,
		Height:       opts.Height,
		ColorFormat:  colorFmt,
		OutputFormat: outFmt,
		Retained:     opts.Retained,
		Config:       animeCfg,
	}, !opts.EnableAnime); err != nil {
		_ = s.Close()
		return nil, err
	}

	if s.vb, err = createPostFullscreenVB(cx, dev, opts.Retained); err != nil {
		_ = s.Close()
		return nil, err
	}
	s.trackedBuffers.add(cx, GPUResource{Label: label + ".vb", Kind: GPUResourceBuffer, Bytes: s.vb.Size(), Owner: "post_process"})
	if s.linearSamp, err = dev.CreateSampler(cx, gpu.SamplerDesc{
		Label:        label + ".blit.samp",
		MinFilter:    gpu.FilterLinear,
		MagFilter:    gpu.FilterLinear,
		MipmapFilter: gpu.FilterLinear,
		AddressU:     gpu.AddressClampToEdge,
		AddressV:     gpu.AddressClampToEdge,
		AddressW:     gpu.AddressClampToEdge,
		Retained:     opts.Retained,
	}); err != nil {
		_ = s.Close()
		return nil, err
	}
	if err := s.buildPipelines(dev, shaders); err != nil {
		_ = s.Close()
		return nil, err
	}
	if err := s.allocTargets(dev); err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

func (s *PostStack3D) buildPipelines(dev *gpu.Device, shaders *postShaderCache) error {
	nextScope := childScope(s.cx)
	blitLayout, err := dev.CreateBindGroupLayoutDesc(nextScope, gpu.BindGroupLayoutDesc{
		Label: s.label + ".blit.layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
	})
	if err != nil {
		disposeScope(nextScope)
		return err
	}
	blitPipe, err := createPostPipeline(nextScope, dev, s.label+".blit", shaders.blit, "fs_blit", blitLayout, s.colorFormat)
	if err != nil {
		_ = blitLayout.Close()
		disposeScope(nextScope)
		return err
	}
	var blitOutPipe *gpu.Pipeline
	if s.outputFormat != s.colorFormat {
		blitOutPipe, err = createPostPipeline(nextScope, dev, s.label+".blit.out", shaders.blit, "fs_blit", blitLayout, s.outputFormat)
		if err != nil {
			_ = postCloseAll(blitPipe, blitLayout)
			disposeScope(nextScope)
			return err
		}
	}
	s.trackedPipelines.release()
	_ = postCloseAll(s.cachedBlitBG, s.blitPipe, s.blitOutPipe, s.blitLayout)
	disposeScope(s.pipeScope)
	s.pipeScope = nextScope
	s.blitLayout = blitLayout
	s.blitPipe = blitPipe
	s.blitOutPipe = blitOutPipe
	s.trackedPipelines.addPipeline(nextScope, s.label+".blit", "post_process")
	if blitOutPipe != nil {
		s.trackedPipelines.addPipeline(nextScope, s.label+".blit.out", "post_process")
	}
	s.cachedBlitSrc = nil
	s.cachedBlitBG = nil
	return nil
}

func (s *PostStack3D) allocTargets(dev *gpu.Device) error {
	sceneRT, err := dev.CreateRenderTarget(s.cx, gpu.RenderTargetDesc{
		Label:       s.label + ".scene",
		Width:       s.width,
		Height:      s.height,
		ColorFormat: s.colorFormat,
		DepthFormat: s.depthFormat,
		Retained:    s.retained,
	})
	if err != nil {
		return err
	}
	pingRT, err := dev.CreateRenderTarget(s.cx, gpu.RenderTargetDesc{
		Label:       s.label + ".ping",
		Width:       s.width,
		Height:      s.height,
		ColorFormat: s.colorFormat,
		Retained:    s.retained,
	})
	if err != nil {
		_ = sceneRT.Close()
		return err
	}
	pongRT, err := dev.CreateRenderTarget(s.cx, gpu.RenderTargetDesc{
		Label:       s.label + ".pong",
		Width:       s.width,
		Height:      s.height,
		ColorFormat: s.colorFormat,
		Retained:    s.retained,
	})
	if err != nil {
		_ = sceneRT.Close()
		_ = pingRT.Close()
		return err
	}
	_ = postCloseAll(s.cachedBlitBG, s.sceneRT, s.pingRT, s.pongRT)
	s.trackedTargets.release()
	s.trackedTargets.addRenderTarget(s.cx, s.label+".scene", "post_target", s.width, s.height, s.colorFormat, s.depthFormat, 1)
	s.trackedTargets.addRenderTarget(s.cx, s.label+".ping", "post_target", s.width, s.height, s.colorFormat, gpu.FormatUndefined, 1)
	s.trackedTargets.addRenderTarget(s.cx, s.label+".pong", "post_target", s.width, s.height, s.colorFormat, gpu.FormatUndefined, 1)
	s.sceneRT = sceneRT
	s.pingRT = pingRT
	s.pongRT = pongRT
	s.cachedBlitSrc = nil
	s.cachedBlitBG = nil
	return nil
}

// SceneTarget returns the stack-managed offscreen 3D color+depth [gpu.RenderTarget].
func (s *PostStack3D) SceneTarget() *gpu.RenderTarget {
	if s == nil || s.closed {
		return nil
	}
	return s.sceneRT
}

// BeginScenePass begins a render pass targeting [PostStack3D.SceneTarget], clearing color to clearColor and depth to 1.0 and storing both attachments for post-processing.
func (s *PostStack3D) BeginScenePass(rec RenderPassRecorder, clearColor core.Color) *gpu.RenderPass {
	if s == nil || s.closed || rec == nil || !s.sceneRT.Valid() {
		return nil
	}
	return rec.BeginRenderPass(gpu.RenderPassDesc{
		Label: s.label + ".scene",
		ColorAttachments: []gpu.ColorAttachment{{
			Texture:    s.sceneRT.Color,
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: clearColor,
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			Texture:      s.sceneRT.Depth,
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   1.0,
		},
	})
}

// SSAO returns the underlying [SSAOPass].
func (s *PostStack3D) SSAO() *SSAOPass {
	if s == nil {
		return nil
	}
	return s.ssao
}

// SSR returns the underlying [SSRPass].
func (s *PostStack3D) SSR() *SSRPass {
	if s == nil {
		return nil
	}
	return s.ssr
}

// DepthOfField returns the underlying [DepthOfFieldPass].
func (s *PostStack3D) DepthOfField() *DepthOfFieldPass {
	if s == nil {
		return nil
	}
	return s.dof
}

// Bloom returns the underlying [BloomPass].
func (s *PostStack3D) Bloom() *BloomPass {
	if s == nil {
		return nil
	}
	return s.bloom
}

// Anime returns the underlying [AnimePostPass].
func (s *PostStack3D) Anime() *AnimePostPass {
	if s == nil {
		return nil
	}
	return s.anime
}

// SetSSAO enables or disables SSAO and updates its configuration. A zero cfg keeps the current configuration, so SetSSAO(false, SSAOConfig{}) only turns the stage off.
func (s *PostStack3D) SetSSAO(enabled bool, cfg SSAOConfig) error {
	if s == nil || s.closed {
		return fmt.Errorf("%w: post stack is not valid", ErrInvalidPostProcess)
	}
	if cfg != (SSAOConfig{}) {
		if err := s.ssao.SetConfig(cfg); err != nil {
			return err
		}
	}
	s.enableSSAO = enabled
	return nil
}

// SetSSR enables or disables Screen-Space Reflections and updates its configuration. A zero cfg keeps the current configuration, so SetSSR(false, SSRConfig{}) only turns the stage off.
func (s *PostStack3D) SetSSR(enabled bool, cfg SSRConfig) error {
	if s == nil || s.closed {
		return fmt.Errorf("%w: post stack is not valid", ErrInvalidPostProcess)
	}
	if cfg != (SSRConfig{}) {
		if err := s.ssr.SetConfig(cfg); err != nil {
			return err
		}
	}
	s.enableSSR = enabled
	return nil
}

// SetSSRNormalTexture attaches an optional view-space normal+roughness texture for the stack's [SSRPass] (nil reconstructs normals from the depth buffer).
func (s *PostStack3D) SetSSRNormalTexture(tex *gpu.Texture) {
	if s == nil || s.closed {
		return
	}
	s.ssrNormalTex = tex
}

// SetDepthOfField enables or disables Depth of Field and updates its configuration. A zero cfg keeps the current configuration, so SetDepthOfField(false, DepthOfFieldConfig{}) only turns the stage off.
func (s *PostStack3D) SetDepthOfField(enabled bool, cfg DepthOfFieldConfig) error {
	if s == nil || s.closed {
		return fmt.Errorf("%w: post stack is not valid", ErrInvalidPostProcess)
	}
	if cfg != (DepthOfFieldConfig{}) {
		if err := s.dof.SetConfig(cfg); err != nil {
			return err
		}
	}
	s.enableDoF = enabled
	return nil
}

// SetBloom enables or disables Bloom and updates its configuration. A zero cfg keeps the current configuration, so SetBloom(false, BloomConfig{}) only turns the stage off.
func (s *PostStack3D) SetBloom(enabled bool, cfg BloomConfig) error {
	if s == nil || s.closed {
		return fmt.Errorf("%w: post stack is not valid", ErrInvalidPostProcess)
	}
	if cfg != (BloomConfig{}) {
		if err := s.bloom.SetConfig(cfg); err != nil {
			return err
		}
	}
	s.enableBloom = enabled
	return nil
}

// SetAnime enables or disables the Colored-Pencil / Cel-Ink + 1980s Rostrum Film Halation pass and updates its configuration. A zero cfg keeps the current configuration, so SetAnime(false, AnimePostConfig{}) only turns the stage off.
func (s *PostStack3D) SetAnime(enabled bool, cfg AnimePostConfig) error {
	if s == nil || s.closed {
		return fmt.Errorf("%w: post stack is not valid", ErrInvalidPostProcess)
	}
	if cfg != (AnimePostConfig{}) {
		if err := s.anime.SetConfig(cfg); err != nil {
			return err
		}
	}
	s.enableAnime = enabled
	return nil
}

// SetAnimeGBuffer attaches an optional 1x `RGBA8Unorm` normal+style-class texture and optional 1x depth texture (such as [AnimeGBufferTarget.ColorTexture] and [AnimeGBufferTarget.DepthTexture]) for the stack's [AnimePostPass]. When gbufColor is nil, [AnimePostPass] falls back to depth-only silhouette and scanline-kink crease detection; when gbufDepth is non-nil, it overrides depthTex for the anime stage (allowing 4x MSAA forward color passes that resolve color without resolving MSAA depth).
func (s *PostStack3D) SetAnimeGBuffer(gbufColor, gbufDepth *gpu.Texture) {
	if s == nil || s.closed {
		return
	}
	s.animeGBufTex = gbufColor
	s.animeDepthTex = gbufDepth
}

// SetCamera refreshes the projection SSAO, SSR, and Anime reconstruct view-space positions with and the clip planes Depth of Field and Anime linearize depth with from cam's projection matrix, keeping every other setting. Call it whenever the camera's projection changes, such as after a resize changes its aspect ratio or a zoom changes its field of view.
func (s *PostStack3D) SetCamera(cam *scene3d.Camera) error {
	if s == nil || s.closed {
		return fmt.Errorf("%w: post stack is not valid", ErrInvalidPostProcess)
	}
	if cam == nil {
		return fmt.Errorf("%w: nil camera", ErrInvalidPostProcess)
	}
	proj := cam.ProjMatrix()
	ssao := s.ssao.Config()
	ssao.ProjMatrix = proj
	ssao.InvProjMatrix = math3d.Mat4{}
	ssr := s.ssr.Config()
	ssr.ProjMatrix = proj
	ssr.InvProjMatrix = math3d.Mat4{}
	dof := s.dof.Config()
	dof.Near, dof.Far, dof.Orthographic, dof.ReversedZ = postClipPlanes(proj)
	anime := s.anime.Config()
	anime.ProjMatrix = proj
	anime.InvProjMatrix = math3d.Mat4{}
	anime.Near, anime.Far, anime.Orthographic, _ = postClipPlanes(proj)
	if err := ssao.Validate(); err != nil {
		return err
	}
	if err := ssr.Validate(); err != nil {
		return err
	}
	if err := dof.Validate(); err != nil {
		return err
	}
	if err := anime.Validate(); err != nil {
		return err
	}
	s.ssao.cfg = ssao.normalized()
	s.ssr.cfg = ssr.normalized()
	s.dof.cfg = dof
	s.anime.cfg = anime.normalized()
	return nil
}

// Width returns the stack's offscreen target width in pixels.
func (s *PostStack3D) Width() uint32 {
	if s == nil {
		return 0
	}
	return s.width
}

// Height returns the stack's offscreen target height in pixels.
func (s *PostStack3D) Height() uint32 {
	if s == nil {
		return 0
	}
	return s.height
}

// ColorFormat returns the offscreen scene and intermediate color target format.
func (s *PostStack3D) ColorFormat() gpu.TextureFormat {
	if s == nil {
		return gpu.FormatUndefined
	}
	return s.colorFormat
}

// DepthFormat returns the offscreen scene depth target format.
func (s *PostStack3D) DepthFormat() gpu.TextureFormat {
	if s == nil {
		return gpu.FormatUndefined
	}
	return s.depthFormat
}

// OutputFormat returns the final destination format (swapchain or dstColor).
func (s *PostStack3D) OutputFormat() gpu.TextureFormat {
	if s == nil {
		return gpu.FormatUndefined
	}
	return s.outputFormat
}

// Valid reports whether the stack and every internal pass and target are live.
func (s *PostStack3D) Valid() bool {
	return s != nil && !s.closed &&
		s.sceneRT.Valid() && s.pingRT.Valid() && s.pongRT.Valid() &&
		s.vb.Valid() && s.blitPipe.Valid() && (s.blitOutPipe == nil || s.blitOutPipe.Valid()) &&
		s.ssao.Valid() && s.ssr.Valid() && s.dof.Valid() && s.bloom.Valid() && s.anime.Valid()
}

func (s *PostStack3D) ensureLive(dev *gpu.Device) error {
	if s == nil || s.closed {
		return fmt.Errorf("%w: post stack is not valid", ErrInvalidPostProcess)
	}
	if s.Valid() {
		return nil
	}
	if !s.retained || !s.sceneRT.Valid() || !s.pingRT.Valid() || !s.pongRT.Valid() || !s.vb.Valid() {
		return fmt.Errorf("%w: post stack is not valid", ErrInvalidPostProcess)
	}
	shaders, err := getPostBlitShaders()
	if err != nil {
		return err
	}
	if !s.blitPipe.Valid() || (s.blitOutPipe != nil && !s.blitOutPipe.Valid()) {
		if err := s.buildPipelines(dev, shaders); err != nil {
			return err
		}
	}
	if err := s.ssao.ensureLive(dev); err != nil {
		return err
	}
	if err := s.ssr.ensureLive(dev); err != nil {
		return err
	}
	if err := s.dof.ensureLive(dev); err != nil {
		return err
	}
	if err := s.bloom.ensureLive(dev); err != nil {
		return err
	}
	return s.anime.ensureLive(dev)
}

// Resize recreates the stack's scene, ping-pong, and per-pass offscreen targets.
func (s *PostStack3D) Resize(dev *gpu.Device, width, height uint32) error {
	if s == nil || s.closed {
		return fmt.Errorf("%w: post stack is not valid", ErrInvalidPostProcess)
	}
	if err := postValidateSize(width, height); err != nil {
		return err
	}
	if dev == nil {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if s.width == width && s.height == height && s.Valid() {
		return nil
	}
	s.width, s.height = width, height
	if err := s.allocTargets(dev); err != nil {
		return err
	}
	if err := s.ssao.Resize(dev, width, height); err != nil {
		return err
	}
	if err := s.ssr.Resize(dev, width, height); err != nil {
		return err
	}
	if err := s.dof.Resize(dev, width, height); err != nil {
		return err
	}
	if err := s.bloom.Resize(dev, width, height); err != nil {
		return err
	}
	if err := s.anime.Resize(dev, width, height); err != nil {
		return err
	}
	return nil
}

// ApplyScene executes all enabled passes on [PostStack3D.SceneTarget]'s color and depth attachments, writing the result into dstColor as [PostStack3D.Apply] does.
func (s *PostStack3D) ApplyScene(dev *gpu.Device, rec RenderPassRecorder, dstColor *gpu.Texture) error {
	if dev == nil {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if err := s.ensureLive(dev); err != nil {
		return err
	}
	return s.Apply(dev, rec, s.sceneRT.Color, s.sceneRT.Depth, dstColor)
}

// Apply executes all enabled passes in order (SSAO -> SSR -> Depth of Field -> Bloom -> Anime) on caller-provided srcColor and depthTex textures, writing the final result into dstColor. A nil dstColor writes to the swapchain in OutputFormat; a texture must have the stack size and either ColorFormat or OutputFormat. srcColor and depthTex must have the stack size too, and dstColor cannot be one of them; a mismatch returns an error wrapping [ErrInvalidPostProcess]. If depthTex is nil, depth-dependent passes (SSAO, SSR, Depth of Field, and Anime unless an explicit 1x G-Buffer depth texture was attached via [PostStack3D.SetAnimeGBuffer]) are skipped; if no pass runs, srcColor is blitted to dstColor.
func (s *PostStack3D) Apply(dev *gpu.Device, rec RenderPassRecorder, srcColor, depthTex, dstColor *gpu.Texture) error {
	if dev == nil {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if err := s.ensureLive(dev); err != nil {
		return err
	}
	if rec == nil {
		return fmt.Errorf("%w: nil render pass recorder", ErrInvalidPostProcess)
	}
	if srcColor == nil || !srcColor.Valid() {
		return fmt.Errorf("%w: invalid source color texture", ErrInvalidPostProcess)
	}
	if depthTex != nil && !depthTex.Valid() {
		return fmt.Errorf("%w: invalid depth texture", ErrInvalidPostProcess)
	}
	if dstColor != nil && !dstColor.Valid() {
		return fmt.Errorf("%w: invalid destination texture", ErrInvalidPostProcess)
	}
	if err := postCheckInputs(s.width, s.height, srcColor, depthTex, dstColor); err != nil {
		return err
	}
	if s.enableSSR && depthTex != nil && s.ssrNormalTex != nil {
		if !s.ssrNormalTex.Valid() {
			return fmt.Errorf("%w: invalid normal/roughness texture", ErrInvalidPostProcess)
		}
		if d := s.ssrNormalTex.Desc(); d.Width != s.width || d.Height != s.height {
			return fmt.Errorf("%w: normal/roughness texture is %dx%d, pass is %dx%d", ErrInvalidPostProcess, d.Width, d.Height, s.width, s.height)
		}
		if dstColor != nil && dstColor == s.ssrNormalTex {
			return fmt.Errorf("%w: destination texture is also an input", ErrInvalidPostProcess)
		}
	}
	animeDepth := depthTex
	if s.animeDepthTex != nil {
		animeDepth = s.animeDepthTex
	}
	if s.enableAnime && animeDepth != nil {
		if s.animeDepthTex != nil {
			if !s.animeDepthTex.Valid() {
				return fmt.Errorf("%w: invalid anime depth texture", ErrInvalidPostProcess)
			}
			if d := s.animeDepthTex.Desc(); d.Width != s.width || d.Height != s.height {
				return fmt.Errorf("%w: anime depth texture is %dx%d, pass is %dx%d", ErrInvalidPostProcess, d.Width, d.Height, s.width, s.height)
			}
			if dstColor != nil && dstColor == s.animeDepthTex {
				return fmt.Errorf("%w: destination texture is also an input", ErrInvalidPostProcess)
			}
		}
		if s.animeGBufTex != nil {
			if !s.animeGBufTex.Valid() {
				return fmt.Errorf("%w: invalid anime gbuffer texture", ErrInvalidPostProcess)
			}
			if d := s.animeGBufTex.Desc(); d.Width != s.width || d.Height != s.height {
				return fmt.Errorf("%w: anime gbuffer texture is %dx%d, pass is %dx%d", ErrInvalidPostProcess, d.Width, d.Height, s.width, s.height)
			}
			if dstColor != nil && dstColor == s.animeGBufTex {
				return fmt.Errorf("%w: destination texture is also an input", ErrInvalidPostProcess)
			}
		}
	}
	dstFmt, err := postDestFormat(dstColor, s.colorFormat, s.outputFormat)
	if err != nil {
		return err
	}

	type stage uint8
	const (
		stageSSAO stage = iota + 1
		stageSSR
		stageDoF
		stageBloom
		stageAnime
	)
	var active [5]stage
	n := 0
	if s.enableSSAO && depthTex != nil {
		active[n] = stageSSAO
		n++
	}
	if s.enableSSR && depthTex != nil {
		active[n] = stageSSR
		n++
	}
	if s.enableDoF && depthTex != nil {
		active[n] = stageDoF
		n++
	}
	if s.enableBloom {
		active[n] = stageBloom
		n++
	}
	if s.enableAnime && animeDepth != nil {
		active[n] = stageAnime
		n++
	}

	if n == 0 {
		pushDebugGroup(rec, "render3d.post.blit")
		defer popDebugGroup(rec)
		if s.cachedBlitSrc != srcColor || !s.cachedBlitBG.Valid() {
			bg, err := dev.CreateBindGroupDesc(s.cx, gpu.BindGroupDesc{
				Label:  s.label + ".blit.bg",
				Layout: s.blitLayout,
				Entries: []gpu.BindGroupEntry{
					{Binding: 0, Texture: srcColor},
					{Binding: 1, Sampler: s.linearSamp},
				},
			})
			if err != nil {
				return err
			}
			_ = postCloseAll(s.cachedBlitBG)
			s.cachedBlitSrc = srcColor
			s.cachedBlitBG = bg
		}
		pipe := postPickPipeline(dstFmt, s.colorFormat, s.blitPipe, s.blitOutPipe)
		passRec := rec
		if s.gpuTimer != nil {
			s.timedRec = timedPassRecorder{rec: rec, timer: s.gpuTimer, label: "post.blit"}
			passRec = &s.timedRec
		}
		shouldDraw := true
		if s.capture != nil && s.capture.Active() {
			s.capture.BeginPass("post.blit", "post", CapturedTarget{
				Label:       s.label + ".blit",
				Width:       int(s.width),
				Height:      int(s.height),
				ColorFormat: dstFmt.String(),
				SampleCount: 1,
				LoadColor:   "clear",
			}, dstColor, false)
			shouldDraw = s.capture.RecordDraw(CapturedDraw{
				ObjectName:    "fullscreen_blit",
				Mesh:          "fullscreen_triangle",
				Material:      "post.blit",
				Shader:        "post.blit",
				PipelineKey:   "post.blit:" + dstFmt.String(),
				BlendState:    "opaque",
				DepthState:    "disabled",
				InstanceCount: 1,
				Triangles:     1,
				Vertices:      3,
			})
			defer s.capture.EndPass()
		}
		if shouldDraw {
			drawPostFullscreen(passRec, s.label+".blit", dstColor, pipe, s.cachedBlitBG, s.vb)
		}
		return nil
	}

	pushDebugGroup(rec, "render3d.post")
	defer popDebugGroup(rec)

	cur := srcColor
	pingNext := true
	for i := range n {
		last := i == n-1
		var target *gpu.Texture
		targetFmt := s.colorFormat
		if last {
			target = dstColor
			targetFmt = dstFmt
		} else {
			if pingNext {
				target = s.pingRT.Color
			} else {
				target = s.pongRT.Color
			}
			pingNext = !pingNext
		}

		passRec := rec
		var err error
		switch active[i] {
		case stageSSAO:
			if s.gpuTimer != nil {
				s.timedRec = timedPassRecorder{rec: rec, timer: s.gpuTimer, label: "post.ssao"}
				passRec = &s.timedRec
			}
			shouldDraw := true
			if s.capture != nil && s.capture.Active() {
				s.capture.BeginPass("post.ssao", "post", CapturedTarget{
					Label:       s.label + ".ssao",
					Width:       int(s.width),
					Height:      int(s.height),
					ColorFormat: targetFmt.String(),
					SampleCount: 1,
					LoadColor:   "clear",
				}, target, false)
				shouldDraw = s.capture.RecordDraw(CapturedDraw{
					ObjectName:    "post.ssao",
					Mesh:          "fullscreen_triangle",
					Material:      "post.ssao",
					Shader:        "post.ssao",
					PipelineKey:   "post.ssao:" + targetFmt.String(),
					BlendState:    "opaque",
					DepthState:    "disabled",
					InstanceCount: 1,
					Triangles:     1,
					Vertices:      3,
				})
			}
			if shouldDraw {
				err = s.ssao.applyTo(dev, passRec, cur, depthTex, target, targetFmt)
			}
			if s.capture != nil && s.capture.Active() {
				s.capture.EndPass()
			}
		case stageSSR:
			if s.gpuTimer != nil {
				s.timedRec = timedPassRecorder{rec: rec, timer: s.gpuTimer, label: "post.ssr"}
				passRec = &s.timedRec
			}
			shouldDraw := true
			if s.capture != nil && s.capture.Active() {
				s.capture.BeginPass("post.ssr", "post", CapturedTarget{
					Label:       s.label + ".ssr",
					Width:       int(s.width),
					Height:      int(s.height),
					ColorFormat: targetFmt.String(),
					SampleCount: 1,
					LoadColor:   "clear",
				}, target, false)
				shouldDraw = s.capture.RecordDraw(CapturedDraw{
					ObjectName:    "post.ssr",
					Mesh:          "fullscreen_triangle",
					Material:      "post.ssr",
					Shader:        "post.ssr",
					PipelineKey:   "post.ssr:" + targetFmt.String(),
					BlendState:    "opaque",
					DepthState:    "disabled",
					InstanceCount: 1,
					Triangles:     1,
					Vertices:      3,
				})
			}
			if shouldDraw {
				err = s.ssr.applyTo(dev, passRec, cur, depthTex, s.ssrNormalTex, target, targetFmt)
			}
			if s.capture != nil && s.capture.Active() {
				s.capture.EndPass()
			}
		case stageDoF:
			if s.gpuTimer != nil {
				s.timedRec = timedPassRecorder{rec: rec, timer: s.gpuTimer, label: "post.dof"}
				passRec = &s.timedRec
			}
			shouldDraw := true
			if s.capture != nil && s.capture.Active() {
				s.capture.BeginPass("post.dof", "post", CapturedTarget{
					Label:       s.label + ".dof",
					Width:       int(s.width),
					Height:      int(s.height),
					ColorFormat: targetFmt.String(),
					SampleCount: 1,
					LoadColor:   "clear",
				}, target, false)
				shouldDraw = s.capture.RecordDraw(CapturedDraw{
					ObjectName:    "post.dof",
					Mesh:          "fullscreen_triangle",
					Material:      "post.dof",
					Shader:        "post.dof",
					PipelineKey:   "post.dof:" + targetFmt.String(),
					BlendState:    "opaque",
					DepthState:    "disabled",
					InstanceCount: 1,
					Triangles:     1,
					Vertices:      3,
				})
			}
			if shouldDraw {
				err = s.dof.applyTo(dev, passRec, cur, depthTex, target, targetFmt)
			}
			if s.capture != nil && s.capture.Active() {
				s.capture.EndPass()
			}
		case stageBloom:
			if s.gpuTimer != nil {
				s.timedRec = timedPassRecorder{rec: rec, timer: s.gpuTimer, label: "post.bloom"}
				passRec = &s.timedRec
			}
			shouldDraw := true
			if s.capture != nil && s.capture.Active() {
				s.capture.BeginPass("post.bloom", "post", CapturedTarget{
					Label:       s.label + ".bloom",
					Width:       int(s.width),
					Height:      int(s.height),
					ColorFormat: targetFmt.String(),
					SampleCount: 1,
					LoadColor:   "clear",
				}, target, false)
				shouldDraw = s.capture.RecordDraw(CapturedDraw{
					ObjectName:    "post.bloom",
					Mesh:          "fullscreen_triangle",
					Material:      "post.bloom",
					Shader:        "post.bloom",
					PipelineKey:   "post.bloom:" + targetFmt.String(),
					BlendState:    "opaque",
					DepthState:    "disabled",
					InstanceCount: 1,
					Triangles:     1,
					Vertices:      3,
				})
			}
			if shouldDraw {
				err = s.bloom.applyTo(dev, passRec, cur, target, targetFmt)
			}
			if s.capture != nil && s.capture.Active() {
				s.capture.EndPass()
			}
		case stageAnime:
			if s.gpuTimer != nil {
				s.timedRec = timedPassRecorder{rec: rec, timer: s.gpuTimer, label: "post.anime"}
				passRec = &s.timedRec
			}
			shouldDraw := true
			if s.capture != nil && s.capture.Active() {
				s.capture.BeginPass("post.anime", "post", CapturedTarget{
					Label:       s.label + ".anime",
					Width:       int(s.width),
					Height:      int(s.height),
					ColorFormat: targetFmt.String(),
					SampleCount: 1,
					LoadColor:   "clear",
				}, target, false)
				shouldDraw = s.capture.RecordDraw(CapturedDraw{
					ObjectName:    "post.anime",
					Mesh:          "fullscreen_triangle",
					Material:      "post.anime",
					Shader:        "post.anime",
					PipelineKey:   "post.anime:" + targetFmt.String(),
					BlendState:    "opaque",
					DepthState:    "disabled",
					InstanceCount: 1,
					Triangles:     1,
					Vertices:      3,
				})
			}
			if shouldDraw {
				err = s.anime.applyTo(dev, passRec, cur, animeDepth, s.animeGBufTex, target, targetFmt)
			}
			if s.capture != nil && s.capture.Active() {
				s.capture.EndPass()
			}
		}
		if err != nil {
			return err
		}
		cur = target
	}
	return nil
}

// Close releases all GPU resources owned by s and its passes. It is safe to call on a nil receiver or more than once.
func (s *PostStack3D) Close() error {
	if s == nil || s.closed {
		return nil
	}
	s.closed = true
	s.trackedPipelines.release()
	s.trackedTargets.release()
	s.trackedBuffers.release()
	s.cachedBlitSrc = nil
	s.ssrNormalTex = nil
	s.animeGBufTex = nil
	s.animeDepthTex = nil
	err := postCloseAll(
		s.cachedBlitBG,
		s.sceneRT, s.pingRT, s.pongRT,
		s.ssao, s.ssr, s.dof, s.bloom, s.anime,
		s.blitPipe, s.blitOutPipe, s.blitLayout,
		s.linearSamp, s.vb,
	)
	disposeScope(s.pipeScope)
	s.pipeScope = nil
	return err
}
