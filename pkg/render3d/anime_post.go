package render3d

import (
	"fmt"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const postAnimeUniformSize = 64 + 16*5 // 144 bytes (mat4x4 + 5 * vec4<f32>)

const postAnimeCommonWGSL = `
struct AnimePostUniform {
	inv_proj: mat4x4<f32>,
	// x = 1/width, y = 1/height, z = near_plane, w = far_plane
	screen: vec4<f32>,
	// x = ink_strength, y = max_ink_dist, z = crease_max_dist, w = night_factor
	ink_params: vec4<f32>,
	// x = halation_intensity, y = starburst_intensity, z = stand_softness, w = chromatic_warmth
	opt_params: vec4<f32>,
	// x = film_shadow_lift, y = vignette, z = has_gbuf, w = orthographic
	film_params: vec4<f32>,
	// rgb = sRGB atmospheric haze ink blend color, w = reversed_z (0 or 1)
	haze: vec4<f32>,
}
`

const postAnimeInkWGSL = postFullscreenVertexWGSL + postAnimeCommonWGSL + `
@group(0) @binding(0) var<uniform> u: AnimePostUniform;
@group(0) @binding(1) var scene_tex: texture_2d<f32>;
@group(0) @binding(2) var gbuf_tex: texture_2d<f32>;
@group(0) @binding(3) var depth_tex: texture_depth_2d;
@group(0) @binding(4) var lin_samp: sampler;
@group(0) @binding(5) var pt_samp: sampler;

// Planar-invariant depth metric:
// - Perspective: linear inverse depth 1/z, which is linear in screen space across any flat 3D polygon.
// - Orthographic: linear view depth z, which is likewise linear in screen space across any flat 3D polygon.
fn anime_depth_metric(d_raw: f32) -> f32 {
	let near_z = u.screen.z;
	let far_z = u.screen.w;
	let is_rev = u.haze.w > 0.5;
	if (u.film_params.w > 0.5) {
		return select(near_z + d_raw * (far_z - near_z), far_z - d_raw * (far_z - near_z), is_rev);
	}
	let num = select(far_z - d_raw * (far_z - near_z), near_z + d_raw * (far_z - near_z), is_rev);
	return max(num / max(near_z * far_z, 1e-6), 1e-6);
}

fn anime_metric_dist(m: f32) -> f32 {
	if (u.film_params.w > 0.5) {
		return max(m, 0.0);
	}
	return 1.0 / max(m, 1e-5);
}

fn anime_view_pos(uv: vec2<f32>, d: f32) -> vec3<f32> {
	let ndc = vec4<f32>(uv.x * 2.0 - 1.0, 1.0 - uv.y * 2.0, d, 1.0);
	let vh = u.inv_proj * ndc;
	var w = vh.w;
	if (abs(w) < 1e-6) {
		w = 1.0;
	}
	return vh.xyz / w;
}

@fragment
fn fs_anime_ink(in: PostVertexOut) -> @location(0) vec4<f32> {
	let texel = u.screen.xy;
	let uv_min = texel * 0.5;
	let uv_max = vec2<f32>(1.0, 1.0) - uv_min;
	let uv = clamp(in.uv, uv_min, uv_max);

	let has_gbuf = u.film_params.z > 0.5;
	var gc = vec4<f32>(0.5, 1.0, 0.5, 0.5);
	if (has_gbuf) {
		gc = textureSampleLevel(gbuf_tex, pt_samp, uv, 0.0);
	}
	let cls0 = gc.a;
	let is_lum = has_gbuf && (cls0 >= 0.88);

	let src = textureSampleLevel(scene_tex, lin_samp, uv, 0.0);
	let luma = dot(src.rgb, vec3<f32>(0.2126, 0.7152, 0.0722));
	let peak = max(src.r, max(src.g, src.b));

	let hal_energy = clamp(smoothstep(0.76, 1.28, peak) * 0.85 + select(0.0, 0.45, is_lum && peak > 0.62), 0.0, 1.5);
	let ink_strength = u.ink_params.x;
	let max_ink_dist = u.ink_params.y;
	if (ink_strength <= 0.0001 || max_ink_dist <= 0.001) {
		return vec4<f32>(src.rgb, hal_energy);
	}

	let uv_n = clamp(uv + vec2<f32>(0.0, -texel.y), uv_min, uv_max);
	let uv_s = clamp(uv + vec2<f32>(0.0,  texel.y), uv_min, uv_max);
	let uv_w = clamp(uv + vec2<f32>(-texel.x, 0.0), uv_min, uv_max);
	let uv_e = clamp(uv + vec2<f32>( texel.x, 0.0), uv_min, uv_max);

	var gn = gc;
	var gs = gc;
	var gw = gc;
	var ge = gc;
	var max_cls = 0.5;
	if (has_gbuf) {
		gn = textureSampleLevel(gbuf_tex, pt_samp, uv_n, 0.0);
		gs = textureSampleLevel(gbuf_tex, pt_samp, uv_s, 0.0);
		gw = textureSampleLevel(gbuf_tex, pt_samp, uv_w, 0.0);
		ge = textureSampleLevel(gbuf_tex, pt_samp, uv_e, 0.0);
		max_cls = max(gc.a, max(max(gn.a, gs.a), max(gw.a, ge.a)));
		if (max_cls < 0.05) {
			return vec4<f32>(src.rgb, hal_energy);
		}
	}

	let dc = textureSampleLevel(depth_tex, pt_samp, uv, 0);
	let dn = textureSampleLevel(depth_tex, pt_samp, uv_n, 0);
	let ds = textureSampleLevel(depth_tex, pt_samp, uv_s, 0);
	let dw = textureSampleLevel(depth_tex, pt_samp, uv_w, 0);
	let de = textureSampleLevel(depth_tex, pt_samp, uv_e, 0);

	let is_rev = u.haze.w > 0.5;
	if (!has_gbuf) {
		let sky = select(min(dc, min(min(dn, ds), min(dw, de))) >= 0.9999, max(dc, max(max(dn, ds), max(dw, de))) <= 1e-7, is_rev);
		if (sky) {
			return vec4<f32>(src.rgb, hal_energy);
		}
	}

	let zc = anime_depth_metric(dc);
	let dist_m = anime_metric_dist(zc);
	if (dist_m >= max_ink_dist) {
		return vec4<f32>(src.rgb, hal_energy);
	}

	let zn = anime_depth_metric(dn);
	let zs = anime_depth_metric(ds);
	let zw = anime_depth_metric(dw);
	let ze = anime_depth_metric(de);

	let lap_h = abs((zw + ze) - 2.0 * zc);
	let lap_v = abs((zn + zs) - 2.0 * zc);
	let z_max = max(zc, max(max(zn, zs), max(zw, ze)));
	let z_min = min(zc, min(min(zn, zs), min(zw, ze)));
	var denom = max(z_max, 1e-5);
	if (u.film_params.w > 0.5) {
		denom = max(abs(zc), 1.0);
	}
	let rel_lap = max(lap_h, lap_v) / denom;
	let rel_span = (z_max - z_min) / denom;

	let silhouette = smoothstep(0.055, 0.17, rel_lap) * smoothstep(0.08, 0.24, rel_span);
	let big_sil = smoothstep(0.18, 0.48, rel_span);

	var crease = 0.0;
	let crease_max = u.ink_params.z;
	if (crease_max > 0.001) {
		let crease_start = crease_max * 0.2962963;
		let crease_dist_fade = 1.0 - smoothstep(crease_start, crease_max, dist_m);
		if (crease_dist_fade > 0.001) {
			if (has_gbuf) {
				if (gc.a > 0.05) {
					let nc_raw = gc.rgb * 2.0 - 1.0;
					let nc = select(vec3<f32>(0.0, 1.0, 0.0), normalize(nc_raw), dot(nc_raw, nc_raw) > 1e-8);
					var n_diff = 0.0;
					if (gn.a > 0.05) {
						let nn = gn.rgb * 2.0 - 1.0;
						if (dot(nn, nn) > 1e-8) { n_diff = max(n_diff, 1.0 - dot(nc, normalize(nn))); }
					}
					if (gs.a > 0.05) {
						let ns = gs.rgb * 2.0 - 1.0;
						if (dot(ns, ns) > 1e-8) { n_diff = max(n_diff, 1.0 - dot(nc, normalize(ns))); }
					}
					if (gw.a > 0.05) {
						let nw = gw.rgb * 2.0 - 1.0;
						if (dot(nw, nw) > 1e-8) { n_diff = max(n_diff, 1.0 - dot(nc, normalize(nw))); }
					}
					if (ge.a > 0.05) {
						let ne = ge.rgb * 2.0 - 1.0;
						if (dot(ne, ne) > 1e-8) { n_diff = max(n_diff, 1.0 - dot(nc, normalize(ne))); }
					}
					crease = smoothstep(0.34, 0.68, n_diff) * 0.52 * crease_dist_fade;
				}
			} else if (select((dc < 0.9999), dc > 1e-7, is_rev) && rel_span < 0.18) {
				// Depth-only fallback: collinearity kink of view-space scanlines across the center texel.
				// On any flat 3D polygon at any tilt, p_w, p_c, p_e are collinear in view space (dot == 1 -> kink == 0).
				let pc = anime_view_pos(uv, dc);
				var kink = 0.0;
				if (select((dw < 0.9999 && de < 0.9999), dw > 1e-7 && de > 1e-7, is_rev)) {
					let vw = pc - anime_view_pos(uv_w, dw);
					let ve = anime_view_pos(uv_e, de) - pc;
					if (dot(vw, vw) > 1e-10 && dot(ve, ve) > 1e-10) {
						kink = max(kink, 1.0 - dot(normalize(vw), normalize(ve)));
					}
				}
				if (select((dn < 0.9999 && ds < 0.9999), dn > 1e-7 && ds > 1e-7, is_rev)) {
					let vn = pc - anime_view_pos(uv_n, dn);
					let vs = anime_view_pos(uv_s, ds) - pc;
					if (dot(vn, vn) > 1e-10 && dot(vs, vs) > 1e-10) {
						kink = max(kink, 1.0 - dot(normalize(vn), normalize(vs)));
					}
				}
				let cont_gate = 1.0 - smoothstep(0.08, 0.16, rel_span);
				crease = smoothstep(0.22, 0.58, kink) * 0.50 * crease_dist_fade * cont_gate;
			}
		}
	}

	let edge_cel = has_gbuf && (max_cls >= 0.62 && max_cls < 0.88);
	let edge_thin = has_gbuf && (gc.a > 0.05 && gc.a < 0.36 && max_cls < 0.60);

	var edge = max(silhouette * (0.72 + 0.28 * big_sil), crease);
	if (edge_thin) {
		edge = edge * 0.44;
	}
	if (!edge_cel) {
		let bg_w = select(0.76, mix(0.62, 0.82, big_sil), has_gbuf);
		edge = edge * bg_w;
	} else {
		edge = clamp(edge * 1.08, 0.0, 1.0);
	}

	let d_s0 = max_ink_dist * 0.2535211; // 90 / 355
	let d_s1 = max_ink_dist * 0.9014085; // 320 / 355
	let d_e0 = max_ink_dist * 0.8732394; // 310 / 355
	let far_fade = (1.0 - smoothstep(d_s0, d_s1, dist_m) * 0.86) * (1.0 - smoothstep(d_e0, max_ink_dist, dist_m));
	let lum_suppress = (1.0 - smoothstep(0.76, 1.16, max(luma, peak * 0.85))) * select(1.0, 0.06, is_lum);
	let max_edge = select(select(0.78, 0.66, has_gbuf), 0.90, edge_cel);
	edge = clamp(edge * ink_strength * far_fade * lum_suppress, 0.0, min(max_edge * max(ink_strength, 1.0), 1.0));

	let night_t = u.ink_params.w;
	let base_ink = mix(vec3<f32>(0.13, 0.10, 0.17), vec3<f32>(0.07, 0.09, 0.20), night_t);
	let colored_pencil = min(src.rgb, vec3<f32>(1.0)) * vec3<f32>(0.36, 0.37, 0.52);
	let pencil_mix = select(select(0.45, 0.70, has_gbuf), 0.20, edge_cel);
	var ink_col = mix(base_ink, colored_pencil, pencil_mix);

	let h_s0 = max_ink_dist * 0.1971831; // 70 / 355
	let h_s1 = max_ink_dist * 0.7887324; // 280 / 355
	let haze_blend = smoothstep(h_s0, h_s1, dist_m) * 0.72;
	ink_col = mix(ink_col, u.haze.rgb * 0.68 + vec3<f32>(0.03, 0.05, 0.12), haze_blend);

	let out_rgb = mix(src.rgb, ink_col, edge);
	return vec4<f32>(out_rgb, hal_energy);
}
`

const postAnimeGlowHWGSL = postFullscreenVertexWGSL + postAnimeCommonWGSL + `
@group(0) @binding(0) var<uniform> u: AnimePostUniform;
@group(0) @binding(1) var ink_tex: texture_2d<f32>;
@group(0) @binding(2) var lin_samp: sampler;

fn extract_anime_glow(uv: vec2<f32>) -> vec4<f32> {
	let s = textureSampleLevel(ink_tex, lin_samp, uv, 0.0);
	let peak = max(s.r, max(s.g, s.b));
	let mist_w = smoothstep(0.64, 1.15, peak);
	let hal_w = max(s.a, smoothstep(0.85, 1.35, peak));
	let rgb = min(s.rgb, vec3<f32>(1.8)) * (mist_w * 0.55 + hal_w * 0.85);
	return vec4<f32>(rgb, hal_w);
}

@fragment
fn fs_anime_glow_h(in: PostVertexOut) -> @location(0) vec4<f32> {
	let dx = vec2<f32>(u.screen.x * 2.35, 0.0);
	let uv_min = u.screen.xy * 0.5;
	let uv_max = vec2<f32>(1.0, 1.0) - uv_min;

	var acc = extract_anime_glow(in.uv) * 0.227027;
	acc = acc + extract_anime_glow(clamp(in.uv + dx * 1.461538, uv_min, uv_max)) * 0.316217;
	acc = acc + extract_anime_glow(clamp(in.uv - dx * 1.461538, uv_min, uv_max)) * 0.316217;
	acc = acc + extract_anime_glow(clamp(in.uv + dx * 3.969231, uv_min, uv_max)) * 0.070270;
	acc = acc + extract_anime_glow(clamp(in.uv - dx * 3.969231, uv_min, uv_max)) * 0.070270;
	return acc;
}
`

const postAnimeGlowVWGSL = postFullscreenVertexWGSL + postAnimeCommonWGSL + `
@group(0) @binding(0) var<uniform> u: AnimePostUniform;
@group(0) @binding(1) var glow_h_tex: texture_2d<f32>;
@group(0) @binding(2) var ink_tex: texture_2d<f32>;
@group(0) @binding(3) var lin_samp: sampler;

@fragment
fn fs_anime_glow_v(in: PostVertexOut) -> @location(0) vec4<f32> {
	let dy = vec2<f32>(0.0, u.screen.y * 2.35);
	let uv_min = u.screen.xy * 0.5;
	let uv_max = vec2<f32>(1.0, 1.0) - uv_min;

	var acc = textureSampleLevel(glow_h_tex, lin_samp, in.uv, 0.0) * 0.227027;
	acc = acc + textureSampleLevel(glow_h_tex, lin_samp, clamp(in.uv + dy * 1.461538, uv_min, uv_max), 0.0) * 0.316217;
	acc = acc + textureSampleLevel(glow_h_tex, lin_samp, clamp(in.uv - dy * 1.461538, uv_min, uv_max), 0.0) * 0.316217;
	acc = acc + textureSampleLevel(glow_h_tex, lin_samp, clamp(in.uv + dy * 3.969231, uv_min, uv_max), 0.0) * 0.070270;
	acc = acc + textureSampleLevel(glow_h_tex, lin_samp, clamp(in.uv - dy * 3.969231, uv_min, uv_max), 0.0) * 0.070270;

	var star = vec3<f32>(0.0);
	let star_int = u.opt_params.y;
	if (star_int > 0.0001) {
		let dir1 = vec2<f32>(u.screen.x * 0.24, u.screen.y * 2.85);
		let dir2 = vec2<f32>(u.screen.x * 2.85, -u.screen.y * 0.24);
		let s1_near = textureSampleLevel(ink_tex, lin_samp, clamp(in.uv + dir1 * 3.36, uv_min, uv_max), 0.0);
		let s1_near_b = textureSampleLevel(ink_tex, lin_samp, clamp(in.uv - dir1 * 3.36, uv_min, uv_max), 0.0);
		let s1_far = textureSampleLevel(ink_tex, lin_samp, clamp(in.uv + dir1 * 7.92, uv_min, uv_max), 0.0);
		let s1_far_b = textureSampleLevel(ink_tex, lin_samp, clamp(in.uv - dir1 * 7.92, uv_min, uv_max), 0.0);
		let s2_near = textureSampleLevel(ink_tex, lin_samp, clamp(in.uv + dir2 * 2.38, uv_min, uv_max), 0.0);
		let s2_near_b = textureSampleLevel(ink_tex, lin_samp, clamp(in.uv - dir2 * 2.38, uv_min, uv_max), 0.0);
		let s2_far = textureSampleLevel(ink_tex, lin_samp, clamp(in.uv + dir2 * 5.61, uv_min, uv_max), 0.0);
		let s2_far_b = textureSampleLevel(ink_tex, lin_samp, clamp(in.uv - dir2 * 5.61, uv_min, uv_max), 0.0);
		star = ((s1_near.rgb * s1_near.a + s1_near_b.rgb * s1_near_b.a) * 0.154 +
			(s1_far.rgb * s1_far.a + s1_far_b.rgb * s1_far_b.a) * 0.066 +
			(s2_near.rgb * s2_near.a + s2_near_b.rgb * s2_near_b.a) * 0.0955 +
			(s2_far.rgb * s2_far.a + s2_far_b.rgb * s2_far_b.a) * 0.0409) * star_int;
	}
	return vec4<f32>(acc.rgb + star, acc.a);
}
`

const postAnimeStandWGSL = postFullscreenVertexWGSL + postAnimeCommonWGSL + `
@group(0) @binding(0) var<uniform> u: AnimePostUniform;
@group(0) @binding(1) var ink_tex: texture_2d<f32>;
@group(0) @binding(2) var glow_tex: texture_2d<f32>;
@group(0) @binding(3) var lin_samp: sampler;

@fragment
fn fs_anime_stand(in: PostVertexOut) -> @location(0) vec4<f32> {
	let texel = u.screen.xy;
	let uv_min = texel * 0.5;
	let uv_max = vec2<f32>(1.0, 1.0) - uv_min;
	let uv = clamp(in.uv, uv_min, uv_max);

	let centered = uv - vec2<f32>(0.5, 0.5);
	let r2 = dot(centered, centered);
	let c0 = textureSampleLevel(ink_tex, lin_samp, uv, 0.0);
	var col = c0.rgb;

	let ca_mix = u.opt_params.w;
	if (ca_mix > 0.0001 && r2 > 0.06) {
		let ca_off = centered * (r2 * 0.60) * texel;
		let cr = textureSampleLevel(ink_tex, lin_samp, clamp(uv + ca_off, uv_min, uv_max), 0.0).r;
		let cb = textureSampleLevel(ink_tex, lin_samp, clamp(uv - ca_off, uv_min, uv_max), 0.0).b;
		col = vec3<f32>(mix(c0.r, cr, ca_mix), c0.g, mix(c0.b, cb, ca_mix));
	}

	let softness = u.opt_params.z;
	if (softness > 0.0001) {
		let s_off = texel * 0.55;
		let n1 = textureSampleLevel(ink_tex, lin_samp, clamp(uv + s_off, uv_min, uv_max), 0.0).rgb;
		let n2 = textureSampleLevel(ink_tex, lin_samp, clamp(uv - s_off, uv_min, uv_max), 0.0).rgb;
		col = mix(col, (n1 + n2) * 0.5, softness);
	}

	let hal_int = u.opt_params.x;
	let night_t = u.ink_params.w;
	if (hal_int > 0.0001) {
		let g_inner = textureSampleLevel(glow_tex, lin_samp, uv, 0.0);
		let h_step = texel * 4.6;
		let g_wide = (
			textureSampleLevel(glow_tex, lin_samp, clamp(uv + h_step, uv_min, uv_max), 0.0) +
			textureSampleLevel(glow_tex, lin_samp, clamp(uv - h_step, uv_min, uv_max), 0.0)
		) * 0.5;

		let self_mask = clamp(c0.a * 0.85, 0.0, 0.82);
		let hal_amber = g_inner.a * vec3<f32>(1.00, 0.56, 0.20) * 0.20;
		let hal_crimson = g_wide.a * vec3<f32>(0.96, 0.20, 0.16) * 0.24;
		let pro_mist = (g_inner.rgb * 0.20 + g_wide.rgb * 0.14) * mix(vec3<f32>(1.0, 0.97, 0.94), vec3<f32>(0.92, 0.95, 1.04), night_t);
		let optical_add = ((hal_amber + hal_crimson) * (1.0 - self_mask) + pro_mist * (1.0 - self_mask * 0.45)) * hal_int;
		col = col + optical_add * (1.0 - 0.58 * clamp(col, vec3<f32>(0.0), vec3<f32>(1.0)));
	}

	let lift_scale = u.film_params.x;
	if (lift_scale > 0.0001) {
		let lift = mix(vec3<f32>(0.010, 0.012, 0.026), vec3<f32>(0.014, 0.015, 0.034), night_t) * lift_scale;
		col = col + lift * (1.0 - clamp(col, vec3<f32>(0.0), vec3<f32>(1.0)));
	}

	let vig = 1.0 - smoothstep(0.18, 0.78, r2) * u.film_params.y;
	col = clamp(col * vig, vec3<f32>(0.0), vec3<f32>(1.0));
	return vec4<f32>(col, 1.0);
}
`

type animePostShaderCache struct {
	once     sync.Once
	err      error
	inkMod   *gpu.ShaderModule
	glowHMod *gpu.ShaderModule
	glowVMod *gpu.ShaderModule
	standMod *gpu.ShaderModule
}

var animePostShaders animePostShaderCache

func getAnimePostShaders() (*animePostShaderCache, error) {
	animePostShaders.once.Do(func() {
		animePostShaders.inkMod = compilePostShader("render3d.post.anime.ink", postAnimeInkWGSL, &animePostShaders.err)
		animePostShaders.glowHMod = compilePostShader("render3d.post.anime.glow_h", postAnimeGlowHWGSL, &animePostShaders.err)
		animePostShaders.glowVMod = compilePostShader("render3d.post.anime.glow_v", postAnimeGlowVWGSL, &animePostShaders.err)
		animePostShaders.standMod = compilePostShader("render3d.post.anime.stand", postAnimeStandWGSL, &animePostShaders.err)
	})
	if animePostShaders.err != nil {
		return nil, animePostShaders.err
	}
	return &animePostShaders, nil
}

// ============================================================================
// Anime Style G-Buffer Target & StaticMegaBatch G-Buffer Pipeline Helper
// ============================================================================

// AnimeGBufferTargetOptions configures [NewAnimeGBufferTarget].
type AnimeGBufferTargetOptions struct {
	Label       string
	Width       uint32
	Height      uint32
	DepthFormat gpu.TextureFormat // defaults to [gpu.FormatDepth32Float] when zero
	ReversedZ   bool              // clears depth to 0.0 instead of 1.0
	Retained    bool
}

// AnimeGBufferTarget manages a 1x full-resolution `RGBA8Unorm` (world-normal * 0.5 + 0.5 in RGB,
// style class [AnimeGBufClassSky]..[AnimeGBufClassLuminous] in alpha) + depth render target consumed
// by [AnimePostPass.ApplyWithGBuffer] and [PostStack3D.SetAnimeGBuffer].
type AnimeGBufferTarget struct {
	cx             *core.Scope
	label          string
	width          uint32
	height         uint32
	depthFormat    gpu.TextureFormat
	reversedZ      bool
	retained       bool
	rt             *gpu.RenderTarget
	trackedTargets trackedResourceSet
	closed         bool
}

// NewAnimeGBufferTarget creates a scope-owned 1x [AnimeGBufferTarget] on dev.
func NewAnimeGBufferTarget(cx *core.Scope, dev *gpu.Device, opts AnimeGBufferTargetOptions) (*AnimeGBufferTarget, error) {
	if err := postValidateSize(opts.Width, opts.Height); err != nil {
		return nil, err
	}
	depthFmt, err := postResolveDepthFormat(opts.DepthFormat)
	if err != nil {
		return nil, err
	}
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	label := opts.Label
	if label == "" {
		label = "render3d.anime_gbuf"
	}
	g := &AnimeGBufferTarget{
		cx:          cx,
		label:       label,
		width:       opts.Width,
		height:      opts.Height,
		depthFormat: depthFmt,
		reversedZ:   opts.ReversedZ,
		retained:    opts.Retained,
	}
	if err := g.alloc(dev); err != nil {
		return nil, err
	}
	return g, nil
}

func (g *AnimeGBufferTarget) alloc(dev *gpu.Device) error {
	rt, err := dev.CreateRenderTarget(g.cx, gpu.RenderTargetDesc{
		Label:       g.label,
		Width:       g.width,
		Height:      g.height,
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: g.depthFormat,
		SampleCount: 1,
		Retained:    g.retained,
	})
	if err != nil {
		return err
	}
	_ = postCloseAll(g.rt)
	g.trackedTargets.release()
	g.trackedTargets.addRenderTarget(g.cx, g.label, "anime_gbuffer", g.width, g.height, gpu.FormatRGBA8Unorm, g.depthFormat, 1)
	g.rt = rt
	return nil
}

// BeginPass begins a render pass on g clearing RGB to neutral normal (0.5, 0.5, 1.0), alpha to
// [AnimeGBufClassSky] (0.0), and depth to 1.0, storing both color and depth attachments.
func (g *AnimeGBufferTarget) BeginPass(rec RenderPassRecorder) *gpu.RenderPass {
	if g == nil || g.closed || rec == nil || !g.rt.Valid() {
		return nil
	}
	return rec.BeginRenderPass(gpu.RenderPassDesc{
		Label: g.label,
		ColorAttachments: []gpu.ColorAttachment{{
			Texture:    g.rt.Color,
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGBA(0x8080ff, 0),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			Texture:      g.rt.Depth,
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   ClearDepth(g.reversedZ),
		},
	})
}

// Resize recreates g's 1x color and depth attachments for a new viewport size.
func (g *AnimeGBufferTarget) Resize(dev *gpu.Device, width, height uint32) error {
	if g == nil || g.closed {
		return fmt.Errorf("%w: anime gbuffer target is not valid", ErrInvalidPostProcess)
	}
	if err := postValidateSize(width, height); err != nil {
		return err
	}
	if dev == nil {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if g.width == width && g.height == height && g.rt.Valid() {
		return nil
	}
	g.width, g.height = width, height
	return g.alloc(dev)
}

// RenderTarget returns the underlying 1x `RGBA8Unorm` + depth [gpu.RenderTarget].
func (g *AnimeGBufferTarget) RenderTarget() *gpu.RenderTarget {
	if g == nil || g.closed {
		return nil
	}
	return g.rt
}

// ColorTexture returns g's `RGBA8Unorm` normal+style-class color attachment.
func (g *AnimeGBufferTarget) ColorTexture() *gpu.Texture {
	if g == nil || g.closed || g.rt == nil {
		return nil
	}
	return g.rt.Color
}

// DepthTexture returns g's 1x depth attachment.
func (g *AnimeGBufferTarget) DepthTexture() *gpu.Texture {
	if g == nil || g.closed || g.rt == nil {
		return nil
	}
	return g.rt.Depth
}

// DepthFormat returns g's depth attachment format.
func (g *AnimeGBufferTarget) DepthFormat() gpu.TextureFormat {
	if g == nil {
		return gpu.FormatUndefined
	}
	return g.depthFormat
}

// Width returns g's width in pixels.
func (g *AnimeGBufferTarget) Width() uint32 {
	if g == nil {
		return 0
	}
	return g.width
}

// Height returns g's height in pixels.
func (g *AnimeGBufferTarget) Height() uint32 {
	if g == nil {
		return 0
	}
	return g.height
}

// Valid reports whether g is open and its underlying render target is live.
func (g *AnimeGBufferTarget) Valid() bool {
	return g != nil && !g.closed && g.rt.Valid()
}

// Close releases g's GPU attachments. It is safe to call on a nil receiver or more than once.
func (g *AnimeGBufferTarget) Close() error {
	if g == nil || g.closed {
		return nil
	}
	g.closed = true
	g.trackedTargets.release()
	err := postCloseAll(g.rt)
	g.rt = nil
	return err
}

// AnimeStaticGBufferWGSLAt returns a portable WGSL shader module for rendering a [StaticMegaBatch]
// into an [AnimeGBufferTarget], binding [CameraWGSL] at `@group(0) @binding(0)` and [StaticMaterialPalette]
// at `@group(paletteGroup) @binding(paletteBinding)`. It honours per-slot [StaticPaletteSlot.DepthLayer]
// via [DepthLayerWGSL] and classifies each slot via [AnimeGBufferHelpersWGSL] (`vs_anime_static_gbuf`,
// `fs_anime_static_gbuf`, and `fs_anime_static_gbuf_arch`).
func AnimeStaticGBufferWGSLAt(paletteGroup, paletteBinding uint32) string {
	return CameraWGSL + DepthLayerWGSL + StaticPaletteWGSLAt(paletteGroup, paletteBinding) +
		StaticBatchVertexInWGSL() + AnimeGBufferHelpersWGSL + `
struct AnimeStaticGBufOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world_normal: vec3<f32>,
	@location(1) mat_slot: f32,
}

@vertex
fn vs_anime_static_gbuf(in: StaticBatchVertexIn) -> AnimeStaticGBufOut {
	var out: AnimeStaticGBufOut;
	let entry = static_palette_entry(in.mat_slot);
	out.clip = apply_depth_layer(camera.view_proj * vec4<f32>(in.world_pos, 1.0), camera.proj, static_palette_depth_layer(entry));
	out.world_normal = in.world_normal;
	out.mat_slot = in.mat_slot;
	return out;
}

@fragment
fn fs_anime_static_gbuf(in: AnimeStaticGBufOut, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {
	let entry = static_palette_entry(in.mat_slot);
	let cls = eval_anime_gbuf_class(entry.pbr_params.w, entry.emissive_cutoff.rgb, 1.0, false);
	return encode_anime_gbuf(in.world_normal, front_facing, cls);
}
`
}

const animeStaticGBufferArchSuffixWGSL = `
@fragment
fn fs_anime_static_gbuf_arch(in: AnimeStaticGBufOut, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {
	return encode_anime_gbuf(in.world_normal, front_facing, 0.46);
}
`

// AnimeStaticGBufferPipelineOptions configures [NewAnimeStaticGBufferPipeline].
type AnimeStaticGBufferPipelineOptions struct {
	Label       string
	Layouts     []*gpu.BindGroupLayout // required bind group layouts matching CameraGroup and paletteGroup
	CullMode    gpu.CullMode           // e.g. [gpu.CullBack] or [gpu.CullNone]
	DepthFormat gpu.TextureFormat      // defaults to [gpu.FormatDepth32Float] when zero
	ReversedZ   bool                   // uses gpu.CompareGreater instead of gpu.CompareLess
	ForceArch   bool                   // when true, writes [AnimeGBufClassArch] regardless of CustomTag
}

// NewAnimeStaticGBufferPipeline builds a 1x `RGBA8Unorm` + depth pipeline that renders [StaticMegaBatch]
// geometry into an [AnimeGBufferTarget] using [AnimeStaticGBufferWGSLAt].
func NewAnimeStaticGBufferPipeline(
	cx *core.Scope,
	dev *gpu.Device,
	paletteGroup, paletteBinding uint32,
	opts AnimeStaticGBufferPipelineOptions,
) (*gpu.Pipeline, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if len(opts.Layouts) == 0 {
		return nil, fmt.Errorf("%w: AnimeStaticGBufferPipelineOptions.Layouts must not be empty", ErrInvalidPostProcess)
	}
	depthFmt, err := postResolveDepthFormat(opts.DepthFormat)
	if err != nil {
		return nil, err
	}
	label := opts.Label
	if label == "" {
		label = "render3d.anime_static_gbuf"
	}
	fragEntry := "fs_anime_static_gbuf"
	src := CameraWGSL + DepthLayerWGSL + StaticPaletteWGSLAt(paletteGroup, paletteBinding) +
		StaticBatchVertexInWGSL() + AnimeGBufferHelpersWGSL + `
struct AnimeStaticGBufOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world_normal: vec3<f32>,
	@location(1) mat_slot: f32,
}

@vertex
fn vs_anime_static_gbuf(in: StaticBatchVertexIn) -> AnimeStaticGBufOut {
	var out: AnimeStaticGBufOut;
	let entry = static_palette_entry(in.mat_slot);
	out.clip = apply_depth_layer(camera.view_proj * vec4<f32>(in.world_pos, 1.0), camera.proj, static_palette_depth_layer(entry));
	out.world_normal = in.world_normal;
	out.mat_slot = in.mat_slot;
	return out;
}
`
	if opts.ForceArch {
		src += animeStaticGBufferArchSuffixWGSL
		fragEntry = "fs_anime_static_gbuf_arch"
	} else {
		src += `
@fragment
fn fs_anime_static_gbuf(in: AnimeStaticGBufOut, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {
	let entry = static_palette_entry(in.mat_slot);
	let cls = eval_anime_gbuf_class(entry.pbr_params.w, entry.emissive_cutoff.rgb, 1.0, false);
	return encode_anime_gbuf(in.world_normal, front_facing, cls);
}
`
	}
	mod, err := compileCachedWGSL(src)
	if err != nil {
		return nil, fmt.Errorf("render3d: compile %s shader: %w", label, err)
	}
	return dev.CreatePipeline(cx, gpu.PipelineDesc{
		Label:         label,
		Layouts:       opts.Layouts,
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_anime_static_gbuf"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: fragEntry},
		VertexBuffers: []gpu.VertexBufferLayout{StaticBatchVertexLayout()},
		SampleCount:   1,
		Primitive: gpu.PrimitiveState{
			Topology:  gpu.TopologyTriangleList,
			FrontFace: gpu.FrontCCW,
			CullMode:  opts.CullMode,
		},
		DepthStencil: &gpu.DepthStencilState{
			Format:       depthFmt,
			DepthWrite:   true,
			DepthCompare: DepthCompare(opts.ReversedZ),
		},
		Targets: []gpu.ColorTargetState{{
			Format:    gpu.FormatRGBA8Unorm,
			WriteMask: gpu.ColorWriteAll,
		}},
	})
}

// ============================================================================
// Anime Colored-Pencil / Cel-Ink + 1980s Rostrum Photography Stand Pass
// ============================================================================

// AnimePostConfig tunes screen-space planar-invariant `1/z` colored-pencil / cel-ink outlines and
// 1980s rostrum photography stand / 35mm film-base halation in [AnimePostPass] and [PostStack3D].
type AnimePostConfig struct {
	// InkStrength scales overall outline and internal normal-crease opacity in [0, 2]. 0 disables ink lines cleanly. Default: 1.0.
	InkStrength float32
	// MaxInkDistance is the world-space distance at which outlines fade completely into atmospheric haze (>= 0; 0 defaults to 355.0).
	MaxInkDistance float32
	// CreaseMaxDistance is the world-space distance within which internal 3D geometric normal creases are drawn (>= 0; 0 defaults to 135.0).
	CreaseMaxDistance float32
	// HalationIntensity scales the half-resolution 1980s amber-to-crimson film-base halation and Pro-Mist diffusion in [0, 3]. 0 skips the half-res glow passes. Default: 1.0.
	HalationIntensity float32
	// StarburstIntensity scales the tilted 8-tap optical cross-starburst streaks on intense lights in [0, 3]. Default: 1.0.
	StarburstIntensity float32
	// StandSoftness blends subtle 2-tap diagonal rostrum acrylic micro-softness in [0, 1]. Default: 0.10.
	StandSoftness float32
	// ChromaticWarmth controls peripheral lens chromatic warmth outside r^2 > 0.06 in [0, 1]. Default: 0.35.
	ChromaticWarmth float32
	// FilmShadowLift scales the vintage 35mm cobalt-violet film-base shadow floor lift in [0, 2]. Default: 1.0.
	FilmShadowLift float32
	// Vignette controls peripheral rostrum exposure falloff in [0, 1]. Default: 0.16.
	Vignette float32
	// NightFactor shifts ink tint, Pro-Mist warmth, and film shadow lift from daytime sepia/cerulean (0) to nocturnal OVA indigo (1) in [0, 1].
	NightFactor float32
	// HazeInkColor is the sRGB atmospheric horizon tint that distant outlines dissolve toward before fading out (each channel in [0, 2]).
	HazeInkColor math3d.Vec3
	// Near and Far are camera clip planes used to linearize [0, 1] depth values when ProjMatrix is zero (or overridden directly when non-zero).
	Near float32
	Far  float32
	// Orthographic selects linear orthographic depth reconstruction when ProjMatrix is zero.
	Orthographic bool
	// ProjMatrix optionally supplies the camera's [0, 1] NDC depth projection matrix (e.g. cam.ProjMatrix()) for clip-plane extraction and depth-only crease reconstruction.
	ProjMatrix math3d.Mat4
	// InvProjMatrix optionally supplies ProjMatrix.Inverse(); when zero, it is computed from ProjMatrix.
	InvProjMatrix math3d.Mat4
}

// DefaultAnimePostConfig returns balanced 1980s gouache/cel ink and subtle rostrum film-halation settings.
func DefaultAnimePostConfig() AnimePostConfig {
	return AnimePostConfig{
		InkStrength:        1.0,
		MaxInkDistance:     355.0,
		CreaseMaxDistance:  135.0,
		HalationIntensity:  1.0,
		StarburstIntensity: 1.0,
		StandSoftness:      0.10,
		ChromaticWarmth:    0.35,
		FilmShadowLift:     1.0,
		Vignette:           0.16,
		NightFactor:        0.0,
		HazeInkColor:       math3d.Vec3{X: 0.72, Y: 0.82, Z: 0.95},
		Near:               0.1,
		Far:                1000.0,
	}
}

// AnimePostConfigFromCamera initializes an [AnimePostConfig] with cam's projection matrix and clip planes
// combined with [DefaultAnimePostConfig] ink and rostrum optical settings.
func AnimePostConfigFromCamera(cam *scene3d.Camera) AnimePostConfig {
	cfg := DefaultAnimePostConfig()
	if cam != nil {
		cfg.ProjMatrix = cam.ProjMatrix()
		cfg.Near, cfg.Far, cfg.Orthographic, _ = postClipPlanes(cfg.ProjMatrix)
	}
	return cfg
}

// Validate checks that every field of c is finite and within its valid range. Every error wraps [ErrInvalidPostProcess].
func (c AnimePostConfig) Validate() error {
	if !finite(c.InkStrength) || c.InkStrength < 0 || c.InkStrength > 2 {
		return fmt.Errorf("%w: anime InkStrength %v must be finite and in [0, 2]", ErrInvalidPostProcess, c.InkStrength)
	}
	if !finite(c.MaxInkDistance) || c.MaxInkDistance < 0 {
		return fmt.Errorf("%w: anime MaxInkDistance %v must be finite and >= 0", ErrInvalidPostProcess, c.MaxInkDistance)
	}
	if !finite(c.CreaseMaxDistance) || c.CreaseMaxDistance < 0 {
		return fmt.Errorf("%w: anime CreaseMaxDistance %v must be finite and >= 0", ErrInvalidPostProcess, c.CreaseMaxDistance)
	}
	if !finite(c.HalationIntensity) || c.HalationIntensity < 0 || c.HalationIntensity > 3 {
		return fmt.Errorf("%w: anime HalationIntensity %v must be finite and in [0, 3]", ErrInvalidPostProcess, c.HalationIntensity)
	}
	if !finite(c.StarburstIntensity) || c.StarburstIntensity < 0 || c.StarburstIntensity > 3 {
		return fmt.Errorf("%w: anime StarburstIntensity %v must be finite and in [0, 3]", ErrInvalidPostProcess, c.StarburstIntensity)
	}
	if !finite(c.StandSoftness) || c.StandSoftness < 0 || c.StandSoftness > 1 {
		return fmt.Errorf("%w: anime StandSoftness %v must be finite and in [0, 1]", ErrInvalidPostProcess, c.StandSoftness)
	}
	if !finite(c.ChromaticWarmth) || c.ChromaticWarmth < 0 || c.ChromaticWarmth > 1 {
		return fmt.Errorf("%w: anime ChromaticWarmth %v must be finite and in [0, 1]", ErrInvalidPostProcess, c.ChromaticWarmth)
	}
	if !finite(c.FilmShadowLift) || c.FilmShadowLift < 0 || c.FilmShadowLift > 2 {
		return fmt.Errorf("%w: anime FilmShadowLift %v must be finite and in [0, 2]", ErrInvalidPostProcess, c.FilmShadowLift)
	}
	if !finite(c.Vignette) || c.Vignette < 0 || c.Vignette > 1 {
		return fmt.Errorf("%w: anime Vignette %v must be finite and in [0, 1]", ErrInvalidPostProcess, c.Vignette)
	}
	if !finite(c.NightFactor) || c.NightFactor < 0 || c.NightFactor > 1 {
		return fmt.Errorf("%w: anime NightFactor %v must be finite and in [0, 1]", ErrInvalidPostProcess, c.NightFactor)
	}
	if !finite3(c.HazeInkColor) ||
		c.HazeInkColor.X < 0 || c.HazeInkColor.X > 2 ||
		c.HazeInkColor.Y < 0 || c.HazeInkColor.Y > 2 ||
		c.HazeInkColor.Z < 0 || c.HazeInkColor.Z > 2 {
		return fmt.Errorf("%w: anime HazeInkColor %v must be finite and in [0, 2]^3", ErrInvalidPostProcess, c.HazeInkColor)
	}
	if c.ProjMatrix != (math3d.Mat4{}) {
		for _, f := range c.ProjMatrix {
			if !finite(f) {
				return fmt.Errorf("%w: anime ProjMatrix contains non-finite value", ErrInvalidPostProcess)
			}
		}
		if c.InvProjMatrix == (math3d.Mat4{}) {
			inv, ok := c.ProjMatrix.Inverse()
			if !ok {
				return fmt.Errorf("%w: anime ProjMatrix is singular", ErrInvalidPostProcess)
			}
			for _, f := range inv {
				if !finite(f) {
					return fmt.Errorf("%w: anime ProjMatrix inverse contains non-finite value", ErrInvalidPostProcess)
				}
			}
		}
		if c.Near != 0 || c.Far != 0 {
			if !finite(c.Near) || !finite(c.Far) || c.Far <= c.Near || (!c.Orthographic && c.Near <= 0) {
				return fmt.Errorf("%w: anime explicit Near/Far invalid (got Near=%v, Far=%v, Ortho=%v)", ErrInvalidPostProcess, c.Near, c.Far, c.Orthographic)
			}
		}
	} else {
		if !finite(c.Near) || !finite(c.Far) || c.Far <= c.Near {
			return fmt.Errorf("%w: anime requires invertible ProjMatrix or Near < Far (got Near=%v, Far=%v)", ErrInvalidPostProcess, c.Near, c.Far)
		}
		if !c.Orthographic && c.Near <= 0 {
			return fmt.Errorf("%w: perspective anime pass requires Near > 0 (got %v)", ErrInvalidPostProcess, c.Near)
		}
	}
	if c.InvProjMatrix != (math3d.Mat4{}) {
		for _, f := range c.InvProjMatrix {
			if !finite(f) {
				return fmt.Errorf("%w: anime InvProjMatrix contains non-finite value", ErrInvalidPostProcess)
			}
		}
	}
	return nil
}

func (c AnimePostConfig) normalized() AnimePostConfig {
	if c.MaxInkDistance == 0 {
		c.MaxInkDistance = 355.0
	}
	if c.CreaseMaxDistance == 0 {
		c.CreaseMaxDistance = 135.0
	}
	if c.ProjMatrix != (math3d.Mat4{}) && c.Near == 0 && c.Far == 0 {
		c.Near, c.Far, c.Orthographic, _ = postClipPlanes(c.ProjMatrix)
	}
	return c
}

func (c AnimePostConfig) resolveProjection(w, h uint32) (invProj math3d.Mat4, near, far float32, ortho, reversedZ bool) {
	var proj math3d.Mat4
	if c.ProjMatrix != (math3d.Mat4{}) {
		proj = c.ProjMatrix
		if c.Near != 0 || c.Far != 0 {
			near, far, ortho = c.Near, c.Far, c.Orthographic
			_, _, _, reversedZ = postClipPlanes(proj)
		} else {
			near, far, ortho, reversedZ = postClipPlanes(proj)
		}
	} else {
		near, far, ortho = c.Near, c.Far, c.Orthographic
		aspect := float32(w) / float32(max(h, 1))
		if ortho {
			proj = math3d.Ortho(-2*aspect, 2*aspect, -2, 2, near, far)
		} else {
			proj = math3d.Perspective(math3d.DegToRad(60), aspect, near, far)
		}
	}
	if c.InvProjMatrix != (math3d.Mat4{}) {
		invProj = c.InvProjMatrix
	} else if inv, ok := proj.Inverse(); ok {
		invProj = inv
	} else {
		invProj = math3d.Mat4Identity()
	}
	return invProj, near, far, ortho, reversedZ
}

// AnimePostPassOptions configures [NewAnimePostPass].
type AnimePostPassOptions struct {
	Label        string
	Width        uint32
	Height       uint32
	ColorFormat  gpu.TextureFormat // intermediate color format: RGBA16Float (default) or 8-bit RGBA/BGRA
	OutputFormat gpu.TextureFormat // destination format; defaults to dev.SurfaceFormat() or FormatRGBA8Unorm
	Retained     bool
	Config       AnimePostConfig
}

// AnimePostPass executes screen-space planar-invariant `1/z` colored-pencil / cel-ink outlines (with
// optional 5-class style G-Buffer via [AnimePostPass.ApplyWithGBuffer] or depth-only fallback via
// [AnimePostPass.Apply]), half-resolution 1980s film-base halation + tilted starburst streaks, and
// rostrum photography stand optical finishing.
type AnimePostPass struct {
	cx           *core.Scope
	label        string
	width        uint32
	height       uint32
	colorFormat  gpu.TextureFormat
	outputFormat gpu.TextureFormat
	retained     bool
	lazyTargets  bool
	cfg          AnimePostConfig

	vb           *gpu.Buffer
	linearSamp   *gpu.Sampler
	nearestSamp  *gpu.Sampler
	uniBuf       *gpu.Buffer
	fallbackGBuf *gpu.Texture

	inkLayout   *gpu.BindGroupLayout
	glowHLayout *gpu.BindGroupLayout
	glowVLayout *gpu.BindGroupLayout

	inkPipe      *gpu.Pipeline
	glowHPipe    *gpu.Pipeline
	glowVPipe    *gpu.Pipeline
	standPipe    *gpu.Pipeline
	standOutPipe *gpu.Pipeline // nil when outputFormat == colorFormat

	inkRT      *gpu.RenderTarget
	glowTempRT *gpu.RenderTarget
	glowRT     *gpu.RenderTarget

	glowHBG         *gpu.BindGroup
	glowVBG         *gpu.BindGroup
	cachedInkSrc    *gpu.Texture
	cachedInkGBuf   *gpu.Texture
	cachedInkDepth  *gpu.Texture
	cachedInkBG     *gpu.BindGroup
	cachedStandGlow *gpu.Texture
	cachedStandBG   *gpu.BindGroup

	att             [1]gpu.ColorAttachment
	scratch         [postAnimeUniformSize]byte
	lastUniform     [postAnimeUniformSize]byte
	lastDev         *gpu.Device
	lastEpoch       uint32
	fallbackEpoch   uint32
	uniformUploaded bool
	trackedTargets  trackedResourceSet
	trackedBuffers  trackedResourceSet
	closed          bool
}

// NewAnimePostPass creates a scope-owned [AnimePostPass] on dev.
func NewAnimePostPass(cx *core.Scope, dev *gpu.Device, opts AnimePostPassOptions) (*AnimePostPass, error) {
	return newAnimePostPass(cx, dev, opts, false)
}

func newAnimePostPass(cx *core.Scope, dev *gpu.Device, opts AnimePostPassOptions, lazyTargets bool) (*AnimePostPass, error) {
	if err := postValidateSize(opts.Width, opts.Height); err != nil {
		return nil, err
	}
	cfg := opts.Config
	if cfg == (AnimePostConfig{}) {
		cfg = DefaultAnimePostConfig()
	}
	if err := cfg.Validate(); err != nil {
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
	shaders, err := getAnimePostShaders()
	if err != nil {
		return nil, err
	}

	label := opts.Label
	if label == "" {
		label = "render3d.anime"
	}

	p := &AnimePostPass{
		cx:           cx,
		label:        label,
		width:        opts.Width,
		height:       opts.Height,
		colorFormat:  colorFmt,
		outputFormat: outFmt,
		retained:     opts.Retained,
		lazyTargets:  lazyTargets,
		cfg:          cfg.normalized(),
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
	if p.uniBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    label + ".u",
		Size:     postAnimeUniformSize,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Retained: opts.Retained,
	}); err != nil {
		_ = p.Close()
		return nil, err
	}
	p.trackedBuffers.add(cx, GPUResource{Label: label + ".u", Kind: GPUResourceBuffer, Bytes: p.uniBuf.Size(), Owner: "post_process"})

	if p.fallbackGBuf, err = dev.CreateTexture(cx, gpu.TextureDesc{
		Label:     label + ".fallback.gbuf",
		Width:     1,
		Height:    1,
		MipLevels: 1,
		Format:    gpu.FormatRGBA8Unorm,
		Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
		Retained:  opts.Retained,
	}); err != nil {
		_ = p.Close()
		return nil, err
	}
	p.uploadFallbackTex(dev)

	if err := p.buildPipelines(dev, shaders); err != nil {
		_ = p.Close()
		return nil, err
	}
	if !lazyTargets {
		if err := p.ensureTargets(dev); err != nil {
			_ = p.Close()
			return nil, err
		}
	}
	return p, nil
}

func (p *AnimePostPass) uploadFallbackTex(dev *gpu.Device) {
	if dev == nil || !p.fallbackGBuf.Valid() {
		return
	}
	// Neutral zero-glow / upward-normal fallback pixel.
	fallbackPix := [4]byte{0, 0, 0, 0}
	dev.WriteTextureMip(p.fallbackGBuf, 0, 0, fallbackPix[:], 4)
	p.fallbackEpoch = dev.Epoch()
}

func (p *AnimePostPass) buildPipelines(dev *gpu.Device, shaders *animePostShaderCache) error {
	inkLayout, err := dev.CreateBindGroupLayoutDesc(p.cx, gpu.BindGroupLayoutDesc{
		Label: p.label + ".ink.layout",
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
		return err
	}
	glowHLayout, err := dev.CreateBindGroupLayoutDesc(p.cx, gpu.BindGroupLayoutDesc{
		Label: p.label + ".glow_h.layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
	})
	if err != nil {
		_ = inkLayout.Close()
		return err
	}
	glowVLayout, err := dev.CreateBindGroupLayoutDesc(p.cx, gpu.BindGroupLayoutDesc{
		Label: p.label + ".glow_v.layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
	})
	if err != nil {
		_ = postCloseAll(inkLayout, glowHLayout)
		return err
	}

	inkPipe, err := createPostPipeline(p.cx, dev, p.label+".ink.pipe", shaders.inkMod, "fs_anime_ink", inkLayout, p.colorFormat)
	if err != nil {
		_ = postCloseAll(inkLayout, glowHLayout, glowVLayout)
		return err
	}
	glowHPipe, err := createPostPipeline(p.cx, dev, p.label+".glow_h.pipe", shaders.glowHMod, "fs_anime_glow_h", glowHLayout, p.colorFormat)
	if err != nil {
		_ = postCloseAll(inkPipe, inkLayout, glowHLayout, glowVLayout)
		return err
	}
	glowVPipe, err := createPostPipeline(p.cx, dev, p.label+".glow_v.pipe", shaders.glowVMod, "fs_anime_glow_v", glowVLayout, p.colorFormat)
	if err != nil {
		_ = postCloseAll(inkPipe, glowHPipe, inkLayout, glowHLayout, glowVLayout)
		return err
	}
	standPipe, err := createPostPipeline(p.cx, dev, p.label+".stand.pipe", shaders.standMod, "fs_anime_stand", glowVLayout, p.colorFormat)
	if err != nil {
		_ = postCloseAll(inkPipe, glowHPipe, glowVPipe, inkLayout, glowHLayout, glowVLayout)
		return err
	}
	var standOutPipe *gpu.Pipeline
	if p.outputFormat != p.colorFormat {
		standOutPipe, err = createPostPipeline(p.cx, dev, p.label+".stand.out", shaders.standMod, "fs_anime_stand", glowVLayout, p.outputFormat)
		if err != nil {
			_ = postCloseAll(inkPipe, glowHPipe, glowVPipe, standPipe, inkLayout, glowHLayout, glowVLayout)
			return err
		}
	}

	_ = postCloseAll(
		p.cachedInkBG, p.glowHBG, p.glowVBG, p.cachedStandBG,
		p.inkPipe, p.glowHPipe, p.glowVPipe, p.standPipe, p.standOutPipe,
		p.inkLayout, p.glowHLayout, p.glowVLayout,
	)
	p.inkLayout = inkLayout
	p.glowHLayout = glowHLayout
	p.glowVLayout = glowVLayout
	p.inkPipe = inkPipe
	p.glowHPipe = glowHPipe
	p.glowVPipe = glowVPipe
	p.standPipe = standPipe
	p.standOutPipe = standOutPipe
	p.glowHBG = nil
	p.glowVBG = nil
	p.cachedInkSrc = nil
	p.cachedInkGBuf = nil
	p.cachedInkDepth = nil
	p.cachedInkBG = nil
	p.cachedStandGlow = nil
	p.cachedStandBG = nil
	return nil
}

func (p *AnimePostPass) halfSize() (uint32, uint32) {
	return max(p.width/2, 1), max(p.height/2, 1)
}

func (p *AnimePostPass) ensureTargets(dev *gpu.Device) error {
	hw, hh := p.halfSize()
	needInk := p.inkRT == nil || !p.inkRT.Valid() || p.inkRT.Width != p.width || p.inkRT.Height != p.height
	needGlow := p.cfg.HalationIntensity > 0 &&
		(p.glowTempRT == nil || !p.glowTempRT.Valid() || p.glowTempRT.Width != hw || p.glowTempRT.Height != hh ||
			p.glowRT == nil || !p.glowRT.Valid() || p.glowRT.Width != hw || p.glowRT.Height != hh)

	if !needInk && !needGlow {
		if p.cfg.HalationIntensity > 0 && (!p.glowHBG.Valid() || !p.glowVBG.Valid()) {
			return p.rebuildGlowBindGroups(dev)
		}
		return nil
	}

	var inkRT, glowTempRT, glowRT *gpu.RenderTarget
	var err error
	if needInk {
		inkRT, err = dev.CreateRenderTarget(p.cx, gpu.RenderTargetDesc{
			Label:       p.label + ".ink",
			Width:       p.width,
			Height:      p.height,
			ColorFormat: p.colorFormat,
			Retained:    p.retained,
		})
		if err != nil {
			return err
		}
	} else {
		inkRT = p.inkRT
	}

	if p.cfg.HalationIntensity > 0 {
		if needGlow {
			glowTempRT, err = dev.CreateRenderTarget(p.cx, gpu.RenderTargetDesc{
				Label:       p.label + ".glow_h",
				Width:       hw,
				Height:      hh,
				ColorFormat: p.colorFormat,
				Retained:    p.retained,
			})
			if err != nil {
				if needInk {
					_ = inkRT.Close()
				}
				return err
			}
			glowRT, err = dev.CreateRenderTarget(p.cx, gpu.RenderTargetDesc{
				Label:       p.label + ".glow_v",
				Width:       hw,
				Height:      hh,
				ColorFormat: p.colorFormat,
				Retained:    p.retained,
			})
			if err != nil {
				_ = glowTempRT.Close()
				if needInk {
					_ = inkRT.Close()
				}
				return err
			}
		} else {
			glowTempRT = p.glowTempRT
			glowRT = p.glowRT
		}
	} else {
		glowTempRT = p.glowTempRT
		glowRT = p.glowRT
	}

	_ = postCloseAll(p.glowHBG, p.glowVBG, p.cachedStandBG)
	p.glowHBG = nil
	p.glowVBG = nil
	p.cachedStandGlow = nil
	p.cachedStandBG = nil

	if needInk && p.inkRT != nil && p.inkRT != inkRT {
		_ = p.inkRT.Close()
	}
	if needGlow {
		if p.glowTempRT != nil && p.glowTempRT != glowTempRT {
			_ = p.glowTempRT.Close()
		}
		if p.glowRT != nil && p.glowRT != glowRT {
			_ = p.glowRT.Close()
		}
	}

	p.inkRT = inkRT
	p.glowTempRT = glowTempRT
	p.glowRT = glowRT
	p.lazyTargets = false

	p.trackedTargets.release()
	if p.inkRT != nil {
		p.trackedTargets.addRenderTarget(p.cx, p.label+".ink", "post_target", p.width, p.height, p.colorFormat, gpu.FormatUndefined, 1)
	}
	if p.glowTempRT != nil {
		p.trackedTargets.addRenderTarget(p.cx, p.label+".glow_h", "post_target", p.glowTempRT.Width, p.glowTempRT.Height, p.colorFormat, gpu.FormatUndefined, 1)
	}
	if p.glowRT != nil {
		p.trackedTargets.addRenderTarget(p.cx, p.label+".glow_v", "post_target", p.glowRT.Width, p.glowRT.Height, p.colorFormat, gpu.FormatUndefined, 1)
	}

	if p.cfg.HalationIntensity > 0 {
		return p.rebuildGlowBindGroups(dev)
	}
	return nil
}

func (p *AnimePostPass) rebuildGlowBindGroups(dev *gpu.Device) error {
	hBG, err := dev.CreateBindGroupDesc(p.cx, gpu.BindGroupDesc{
		Label:  p.label + ".glow_h.bg",
		Layout: p.glowHLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: p.uniBuf, Size: postAnimeUniformSize},
			{Binding: 1, Texture: p.inkRT.Color},
			{Binding: 2, Sampler: p.linearSamp},
		},
	})
	if err != nil {
		return err
	}
	vBG, err := dev.CreateBindGroupDesc(p.cx, gpu.BindGroupDesc{
		Label:  p.label + ".glow_v.bg",
		Layout: p.glowVLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: p.uniBuf, Size: postAnimeUniformSize},
			{Binding: 1, Texture: p.glowTempRT.Color},
			{Binding: 2, Texture: p.inkRT.Color},
			{Binding: 3, Sampler: p.linearSamp},
		},
	})
	if err != nil {
		_ = hBG.Close()
		return err
	}
	_ = postCloseAll(p.glowHBG, p.glowVBG)
	p.glowHBG = hBG
	p.glowVBG = vBG
	return nil
}

// Config returns the active normalized [AnimePostConfig].
func (p *AnimePostPass) Config() AnimePostConfig {
	if p == nil {
		return AnimePostConfig{}
	}
	return p.cfg
}

// SetConfig validates and updates the pass's [AnimePostConfig].
func (p *AnimePostPass) SetConfig(cfg AnimePostConfig) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: anime post pass is not valid", ErrInvalidPostProcess)
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	p.cfg = cfg.normalized()
	return nil
}

// Width returns the pass width in pixels.
func (p *AnimePostPass) Width() uint32 {
	if p == nil {
		return 0
	}
	return p.width
}

// Height returns the pass height in pixels.
func (p *AnimePostPass) Height() uint32 {
	if p == nil {
		return 0
	}
	return p.height
}

// Valid reports whether p's GPU resources are open and live.
func (p *AnimePostPass) Valid() bool {
	if p == nil || p.closed {
		return false
	}
	if !p.vb.Valid() || !p.linearSamp.Valid() || !p.nearestSamp.Valid() || !p.uniBuf.Valid() || !p.fallbackGBuf.Valid() {
		return false
	}
	if !p.inkPipe.Valid() || !p.glowHPipe.Valid() || !p.glowVPipe.Valid() || !p.standPipe.Valid() ||
		(p.standOutPipe != nil && !p.standOutPipe.Valid()) {
		return false
	}
	if !p.lazyTargets {
		if !p.inkRT.Valid() {
			return false
		}
		if p.cfg.HalationIntensity > 0 && p.glowRT != nil && (!p.glowTempRT.Valid() || !p.glowRT.Valid()) {
			return false
		}
	}
	return true
}

func (p *AnimePostPass) ensureLive(dev *gpu.Device) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: anime post pass is not valid", ErrInvalidPostProcess)
	}
	if p.Valid() {
		if dev != nil && p.fallbackEpoch != dev.Epoch() {
			p.uploadFallbackTex(dev)
		}
		return nil
	}
	if !p.retained || !p.vb.Valid() || !p.linearSamp.Valid() || !p.nearestSamp.Valid() || !p.uniBuf.Valid() || !p.fallbackGBuf.Valid() {
		return fmt.Errorf("%w: anime post pass is not valid", ErrInvalidPostProcess)
	}
	p.uploadFallbackTex(dev)
	shaders, err := getAnimePostShaders()
	if err != nil {
		return err
	}
	if err := p.buildPipelines(dev, shaders); err != nil {
		return err
	}
	if !p.lazyTargets {
		return p.ensureTargets(dev)
	}
	return nil
}

// Resize updates the pass dimensions and recreates allocated offscreen targets.
func (p *AnimePostPass) Resize(dev *gpu.Device, width, height uint32) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: anime post pass is not valid", ErrInvalidPostProcess)
	}
	if err := postValidateSize(width, height); err != nil {
		return err
	}
	if dev == nil {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if p.width == width && p.height == height && p.Valid() {
		return nil
	}
	p.width, p.height = width, height
	_ = postCloseAll(p.cachedInkBG, p.glowHBG, p.glowVBG, p.cachedStandBG)
	p.cachedInkSrc = nil
	p.cachedInkGBuf = nil
	p.cachedInkDepth = nil
	p.cachedInkBG = nil
	p.glowHBG = nil
	p.glowVBG = nil
	p.cachedStandGlow = nil
	p.cachedStandBG = nil
	if p.lazyTargets && p.inkRT == nil {
		return nil
	}
	if !p.inkLayout.Valid() && p.retained {
		shaders, err := getAnimePostShaders()
		if err != nil {
			return err
		}
		if err := p.buildPipelines(dev, shaders); err != nil {
			return err
		}
	}
	return p.ensureTargets(dev)
}

// Apply evaluates planar-invariant `1/z` silhouettes, depth-reconstructed internal creases, and 1980s
// rostrum film halation without an explicit style G-Buffer texture, writing into dstColor (or the
// swapchain when dstColor is nil).
func (p *AnimePostPass) Apply(dev *gpu.Device, rec RenderPassRecorder, srcColor, depthTex, dstColor *gpu.Texture) error {
	return p.ApplyWithGBuffer(dev, rec, srcColor, depthTex, nil, dstColor)
}

// ApplyWithGBuffer evaluates 5-class colored-pencil / cel-ink outlines using optional gbufTex (`RGBA8Unorm`
// normal * 0.5 + 0.5 in RGB and [AnimeGBufClassSky]..[AnimeGBufClassLuminous] in alpha, falling back to
// depth-only mode when gbufTex is nil) and 1980s rostrum film halation, writing into dstColor (or the
// swapchain when dstColor is nil).
func (p *AnimePostPass) ApplyWithGBuffer(dev *gpu.Device, rec RenderPassRecorder, srcColor, depthTex, gbufTex, dstColor *gpu.Texture) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: anime post pass is not valid", ErrInvalidPostProcess)
	}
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
	if gbufTex != nil && !gbufTex.Valid() {
		return fmt.Errorf("%w: invalid anime gbuffer texture", ErrInvalidPostProcess)
	}
	if dstColor != nil && !dstColor.Valid() {
		return fmt.Errorf("%w: invalid destination texture", ErrInvalidPostProcess)
	}
	if err := postCheckInputs(p.width, p.height, srcColor, depthTex, dstColor); err != nil {
		return err
	}
	if gbufTex != nil {
		if d := gbufTex.Desc(); d.Width != p.width || d.Height != p.height {
			return fmt.Errorf("%w: anime gbuffer texture is %dx%d, pass is %dx%d", ErrInvalidPostProcess, d.Width, d.Height, p.width, p.height)
		}
		if dstColor != nil && dstColor == gbufTex {
			return fmt.Errorf("%w: destination texture is also an input", ErrInvalidPostProcess)
		}
	}
	dstFmt, err := postDestFormat(dstColor, p.colorFormat, p.outputFormat)
	if err != nil {
		return err
	}
	return p.applyTo(dev, rec, srcColor, depthTex, gbufTex, dstColor, dstFmt)
}

func (p *AnimePostPass) applyTo(dev *gpu.Device, rec RenderPassRecorder, srcColor, depthTex, gbufTex, dstColor *gpu.Texture, dstFmt gpu.TextureFormat) error {
	pushDebugGroup(rec, "render3d.post.anime")
	defer popDebugGroup(rec)

	if err := p.ensureLive(dev); err != nil {
		return err
	}
	if err := p.ensureTargets(dev); err != nil {
		return err
	}

	invProj, nearZ, farZ, ortho, reversedZ := p.cfg.resolveProjection(p.width, p.height)
	bindGBuf := p.fallbackGBuf
	var hasGBuf, orthoFlag, revZFlag float32
	if gbufTex != nil && gbufTex.Valid() {
		bindGBuf = gbufTex
		hasGBuf = 1.0
	}
	if ortho {
		orthoFlag = 1.0
	}
	if reversedZ {
		revZFlag = 1.0
	}

	buf := p.scratch[:]
	postPutMat4(buf, 0, invProj)
	postPutFloat32(buf, 64, 1.0/float32(p.width))
	postPutFloat32(buf, 68, 1.0/float32(p.height))
	postPutFloat32(buf, 72, nearZ)
	postPutFloat32(buf, 76, farZ)
	postPutFloat32(buf, 80, p.cfg.InkStrength)
	postPutFloat32(buf, 84, p.cfg.MaxInkDistance)
	postPutFloat32(buf, 88, p.cfg.CreaseMaxDistance)
	postPutFloat32(buf, 92, p.cfg.NightFactor)
	postPutFloat32(buf, 96, p.cfg.HalationIntensity)
	postPutFloat32(buf, 100, p.cfg.StarburstIntensity)
	postPutFloat32(buf, 104, p.cfg.StandSoftness)
	postPutFloat32(buf, 108, p.cfg.ChromaticWarmth)
	postPutFloat32(buf, 112, p.cfg.FilmShadowLift)
	postPutFloat32(buf, 116, p.cfg.Vignette)
	postPutFloat32(buf, 120, hasGBuf)
	postPutFloat32(buf, 124, orthoFlag)
	postPutFloat32(buf, 128, p.cfg.HazeInkColor.X)
	postPutFloat32(buf, 132, p.cfg.HazeInkColor.Y)
	postPutFloat32(buf, 136, p.cfg.HazeInkColor.Z)
	postPutFloat32(buf, 140, revZFlag)

	epoch := dev.Epoch()
	if !p.uniformUploaded || p.lastDev != dev || p.lastEpoch != epoch || p.lastUniform != p.scratch {
		dev.WriteBuffer(p.uniBuf, 0, buf)
		p.lastUniform = p.scratch
		p.lastDev = dev
		p.lastEpoch = epoch
		p.uniformUploaded = true
	}

	if p.cachedInkSrc != srcColor || p.cachedInkGBuf != bindGBuf || p.cachedInkDepth != depthTex || !p.cachedInkBG.Valid() {
		bg, err := dev.CreateBindGroupDesc(p.cx, gpu.BindGroupDesc{
			Label:  p.label + ".ink.bg",
			Layout: p.inkLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: p.uniBuf, Size: postAnimeUniformSize},
				{Binding: 1, Texture: srcColor},
				{Binding: 2, Texture: bindGBuf},
				{Binding: 3, Texture: depthTex},
				{Binding: 4, Sampler: p.linearSamp},
				{Binding: 5, Sampler: p.nearestSamp},
			},
		})
		if err != nil {
			return err
		}
		_ = postCloseAll(p.cachedInkBG)
		p.cachedInkSrc = srcColor
		p.cachedInkGBuf = bindGBuf
		p.cachedInkDepth = depthTex
		p.cachedInkBG = bg
	}

	// 1. Planar-invariant 1/z colored-pencil / cel-ink pass -> inkRT (RGB = inked scene, A = halation energy).
	drawPostFullscreenScratch(rec, p.label+".ink", p.inkRT.Color, p.inkPipe, p.cachedInkBG, p.vb, &p.att)

	// 2. Half-res 1980s Film Halation + Pro-Mist + tilted cross-starburst passes (when HalationIntensity > 0).
	glowTex := p.fallbackGBuf
	if p.cfg.HalationIntensity > 0 {
		drawPostFullscreenScratch(rec, p.label+".glow_h", p.glowTempRT.Color, p.glowHPipe, p.glowHBG, p.vb, &p.att)
		drawPostFullscreenScratch(rec, p.label+".glow_v", p.glowRT.Color, p.glowVPipe, p.glowVBG, p.vb, &p.att)
		glowTex = p.glowRT.Color
	}

	if p.cachedStandGlow != glowTex || !p.cachedStandBG.Valid() {
		bg, err := dev.CreateBindGroupDesc(p.cx, gpu.BindGroupDesc{
			Label:  p.label + ".stand.bg",
			Layout: p.glowVLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: p.uniBuf, Size: postAnimeUniformSize},
				{Binding: 1, Texture: p.inkRT.Color},
				{Binding: 2, Texture: glowTex},
				{Binding: 3, Sampler: p.linearSamp},
			},
		})
		if err != nil {
			return err
		}
		_ = postCloseAll(p.cachedStandBG)
		p.cachedStandGlow = glowTex
		p.cachedStandBG = bg
	}

	// 3. Rostrum photography stand composite -> dstColor (or swapchain).
	standPipe := postPickPipeline(dstFmt, p.colorFormat, p.standPipe, p.standOutPipe)
	drawPostFullscreenScratch(rec, p.label+".stand", dstColor, standPipe, p.cachedStandBG, p.vb, &p.att)
	return nil
}

// Close releases all GPU resources owned by p. It is safe to call on a nil receiver or more than once.
func (p *AnimePostPass) Close() error {
	if p == nil || p.closed {
		return nil
	}
	p.closed = true
	p.trackedTargets.release()
	p.trackedBuffers.release()
	p.cachedInkSrc = nil
	p.cachedInkGBuf = nil
	p.cachedInkDepth = nil
	p.cachedStandGlow = nil
	return postCloseAll(
		p.cachedInkBG, p.glowHBG, p.glowVBG, p.cachedStandBG,
		p.inkRT, p.glowTempRT, p.glowRT,
		p.fallbackGBuf,
		p.inkPipe, p.glowHPipe, p.glowVPipe, p.standPipe, p.standOutPipe,
		p.inkLayout, p.glowHLayout, p.glowVLayout,
		p.uniBuf, p.linearSamp, p.nearestSamp, p.vb,
	)
}
