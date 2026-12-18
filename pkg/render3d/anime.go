package render3d

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// AnimeTagStride is the multiplier separating the integer [AnimeMaterialKind] from a caller's per-slot
// sub-tag in [0, 7] when packed into [StaticPaletteSlot.CustomTag] via [PackAnimeCustomTag].
const AnimeTagStride float32 = 8.0

// Canonical style-class alpha values written into an [AnimeGBufferTarget] (`RGBA8Unorm` alpha channel)
// and consumed by [AnimePostPass] to distinguish sky, hand-painted gouache background tracks, foreground
// cel-painted subjects, and ink-suppressing luminous emitters.
const (
	// AnimeGBufClassSky marks cleared sky/background pixels (suppresses outlines).
	AnimeGBufClassSky float32 = 0.00
	// AnimeGBufClassGround marks gouache roads, sidewalks, plazas, and terrain (thin colored-pencil weight).
	AnimeGBufClassGround float32 = 0.22
	// AnimeGBufClassFoliage marks poster-color clustered foliage, hedges, trees, and flowers.
	AnimeGBufClassFoliage float32 = 0.32
	// AnimeGBufClassArch marks gouache background architecture, concrete, wood, stone, and towers.
	AnimeGBufClassArch float32 = 0.46
	// AnimeGBufClassCel marks foreground cel-painted characters, vehicles, signs, and props (crisp dark cel ink).
	AnimeGBufClassCel float32 = 0.76
	// AnimeGBufClassLuminous marks glowing lamps, lanterns, and neon cores (suppresses ink lines, boosts film halation).
	AnimeGBufClassLuminous float32 = 0.94
)

// AnimeMaterialKind classifies a 3D surface into one of the five tracks of the dual-track Gouache Background +
// Cel-Paint surface and screen-space ink pipeline.
type AnimeMaterialKind uint8

const (
	// AnimeKindGouacheArch shades static architecture, walls, concrete, wood, and towers as opaque poster-color /
	// gouache background art with Nyquist-band-limited diagonal flat-brush bristle streaks, vertical concrete
	// rain-drip stains, paper tooth, feathered 3-tone brushwork washes, and colored-pencil G-Buffer outlines.
	AnimeKindGouacheArch AnimeMaterialKind = iota
	// AnimeKindGouacheGround shades roads, sidewalks, plazas, and terrain with broad warm-dry vs cool-damp
	// FBM gouache washes and delicate thin colored-pencil G-Buffer outlines.
	AnimeKindGouacheGround
	// AnimeKindGouacheFoliage shades trees, hedges, grass, and flower clusters with height-seeded poster-color
	// yellow-green highlight and cobalt-green shadow dabs.
	AnimeKindGouacheFoliage
	// AnimeKindCelSubject shades foreground characters, vehicles, signs, and interactive props with razor-sharp
	// derivative-antialiased 3-band flat cel paint, a stepped specular highlight band, a binary backlight rim,
	// and crisp dark sumi/cel ink in [AnimePostPass].
	AnimeKindCelSubject
	// AnimeKindLuminous marks glowing light fixtures, lanterns, lamps, and neon signage so [AnimePostPass]
	// suppresses dark ink lines across glowing cores while boosting 80s amber-crimson film halation.
	AnimeKindLuminous
)

// Valid reports whether k is one of the five defined [AnimeMaterialKind] constants.
func (k AnimeMaterialKind) Valid() bool {
	return k <= AnimeKindLuminous
}

// String returns the canonical lowercase name of k.
func (k AnimeMaterialKind) String() string {
	switch k {
	case AnimeKindGouacheArch:
		return "gouache_arch"
	case AnimeKindGouacheGround:
		return "gouache_ground"
	case AnimeKindGouacheFoliage:
		return "gouache_foliage"
	case AnimeKindCelSubject:
		return "cel_subject"
	case AnimeKindLuminous:
		return "luminous"
	default:
		return "unknown"
	}
}

// PackAnimeCustomTag packs kind (clamped to [AnimeKindGouacheArch]..[AnimeKindLuminous]) and a caller-defined
// subTag in [0, 7] (for example a wet-surface flag in [0, 1]) into a single float32 suitable for
// [StaticPaletteSlot.CustomTag] (`entry.pbr_params.w` in [StaticPaletteWGSLAt]).
func PackAnimeCustomTag(kind AnimeMaterialKind, subTag float32) float32 {
	if kind > AnimeKindLuminous {
		kind = AnimeKindLuminous
	}
	if !finite(subTag) || subTag < 0 {
		subTag = 0
	} else if subTag > 7 {
		subTag = 7
	}
	return subTag + float32(kind)*AnimeTagStride
}

// UnpackAnimeCustomTag extracts the [AnimeMaterialKind] and caller subTag in [0, 7] packed by [PackAnimeCustomTag],
// matching `anime_unpack_kind` and `anime_unpack_sub_tag` in [AnimeSurfaceWGSL].
func UnpackAnimeCustomTag(raw float32) (kind AnimeMaterialKind, subTag float32) {
	if !finite(raw) || raw <= 0 {
		return AnimeKindGouacheArch, 0
	}
	kf := float32(math.Floor(float64(raw*0.125 + 0.001)))
	ki := int(kf)
	if ki < 0 {
		ki = 0
	} else if ki > int(AnimeKindLuminous) {
		ki = int(AnimeKindLuminous)
	}
	sub := raw - kf*AnimeTagStride
	if sub < 0 {
		sub = 0
	} else if sub > 7 {
		sub = 7
	}
	return AnimeMaterialKind(ki), sub
}

// AnimeGBufferClass returns the G-Buffer alpha class in [0, 1] written for a [StaticPaletteSlot] given its
// [AnimeMaterialKind], peak linear emissive channel (after multiplying palette emissive, emissive texture,
// and nightGlow), nocturnal glow scale, and whether architectural class is forced (for example on parallax
// interior window quads that reuse CustomTag for room modes). It matches `eval_anime_gbuf_class` in [AnimeGBufferHelpersWGSL].
func AnimeGBufferClass(kind AnimeMaterialKind, emissivePeak, nightGlow float32, forceArch bool) float32 {
	if forceArch {
		return AnimeGBufClassArch
	}
	if emissivePeak > 0.55 {
		return AnimeGBufClassLuminous
	}
	switch kind {
	case AnimeKindLuminous:
		if nightGlow > 0.25 {
			return AnimeGBufClassLuminous
		}
		return AnimeGBufClassCel
	case AnimeKindCelSubject:
		return AnimeGBufClassCel
	case AnimeKindGouacheFoliage:
		return AnimeGBufClassFoliage
	case AnimeKindGouacheGround:
		return AnimeGBufClassGround
	default:
		return AnimeGBufClassArch
	}
}

// AnimeGBufferHelpersWGSL provides portable WGSL helpers for encoding world-space geometric normals and
// style classes into an `RGBA8Unorm` G-Buffer attachment consumed by [AnimePostPass]:
//   - `eval_anime_gbuf_class(raw_tag, emissive_rgb, night_glow, force_arch) -> f32`
//   - `encode_anime_gbuf(world_normal, front_facing, cls) -> vec4<f32>`
const AnimeGBufferHelpersWGSL = `
fn eval_anime_gbuf_class(raw_tag: f32, emissive_rgb: vec3<f32>, night_glow: f32, force_arch: bool) -> f32 {
	if (force_arch) {
		return 0.46;
	}
	let em = emissive_rgb * night_glow;
	let em_lum = max(em.r, max(em.g, em.b));
	if (em_lum > 0.55) {
		return 0.94;
	}
	let kind = clamp(i32(floor(raw_tag * 0.125 + 0.001)), 0, 4);
	if (kind == 4) {
		if (night_glow > 0.25) {
			return 0.94;
		}
		return 0.76;
	}
	if (kind == 3) {
		return 0.76;
	}
	if (kind == 2) {
		return 0.32;
	}
	if (kind == 1) {
		return 0.22;
	}
	return 0.46;
}

fn encode_anime_gbuf(world_normal: vec3<f32>, front_facing: bool, cls: f32) -> vec4<f32> {
	let n_len = length(world_normal);
	var raw_n = vec3<f32>(0.0, 1.0, 0.0);
	if (n_len > 1e-5) {
		raw_n = world_normal / n_len;
	}
	let n = select(-raw_n, raw_n, front_facing);
	return vec4<f32>(n * 0.5 + 0.5, cls);
}
`

// AnimeSurfaceWGSL is a self-contained, portable WGSL library implementing dual-track 1980s Gouache Background
// brushwork + Cel-Paint surface shading, posterized local light pools, twin diagonal glass reflection bands,
// layered background-art aerial perspective haze, and high-saturation soft-shoulder tone mapping.
//
// It declares no global `@group` bindings so it can be concatenated into any custom forward, clustered, CSM,
// or [StaticMegaBatch] shader without consuming bind group slots. All math avoids `exp`/`exp2`/`log`/`log2`
// builtins and guards `pow` at `x <= 0`, running identically across WebGPU, Metal, Vulkan, Direct3D 11,
// OpenGL 3.3, OpenGL ES 3.0, WebGL 2, and NSGo's software renderer.
//
// Core WGSL types and entry helpers:
//   - `AnimeEnv`, `default_anime_env(to_light, light_color, sky_color) -> AnimeEnv`
//   - `AnimeSurfaceInput`
//   - `anime_unpack_kind(raw_tag) -> i32`, `anime_unpack_sub_tag(raw_tag) -> f32`, `anime_unpack_wet_flag(raw_tag) -> f32`
//   - `anime_world_uv(world_pos, geom_n) -> vec2<f32>`
//   - `anime_gouache_pigment(c_in, sat_boost) -> vec3<f32>`
//   - `anime_glass_bands(x, fw) -> f32`
//   - `anime_posterize_light_pool(local_lit, brush_jitter) -> vec3<f32>`
//   - `anime_apply_layered_haze(lit, dist, view_dir, env) -> vec3<f32>`
//   - `anime_tonemap_srgb(hdr_in) -> vec3<f32>`
//   - `shade_anime_surface_filtered(in, env, wuv_fw, band_fw) -> vec4<f32>` (derivative-free core matching [EvaluateAnimeSurface])
//   - `shade_anime_surface_env(in, env, band_fw_hint) -> vec4<f32>` (computes `dpdx`/`dpdy` Nyquist filter width automatically)
const AnimeSurfaceWGSL = `
struct AnimeEnv {
	sun_dir: vec3<f32>,
	sun_color: vec3<f32>,
	hemi_sky: vec3<f32>,
	fog_color: vec3<f32>,
	rose_color: vec3<f32>,
	glow_color: vec3<f32>,
	glow_strength: f32,
	scatter_sun_dir: vec3<f32>,
	afterglow: f32,
	night_glow: f32,
	fog_far: f32,
	haze_enabled: f32,
	exposure: f32,
}

struct AnimeSurfaceInput {
	world_pos: vec3<f32>,
	geom_normal: vec3<f32>,
	view_dir: vec3<f32>,
	dist: f32,
	base_color: vec3<f32>,
	metallic: f32,
	roughness: f32,
	raw_tag: f32,
	shadow_vis: f32,
	ambient_occ: f32,
	damp: f32,
	puddle: f32,
	local_lights: vec3<f32>,
	emissive: vec3<f32>,
}

fn default_anime_env(to_light: vec3<f32>, light_color: vec3<f32>, sky_color: vec3<f32>) -> AnimeEnv {
	var env: AnimeEnv;
	env.sun_dir = to_light;
	env.sun_color = light_color;
	env.hemi_sky = sky_color;
	env.fog_color = vec3<f32>(0.52, 0.68, 0.92);
	env.rose_color = vec3<f32>(0.78, 0.42, 0.56);
	env.glow_color = vec3<f32>(1.0, 0.78, 0.48);
	env.glow_strength = 0.0;
	env.scatter_sun_dir = to_light;
	env.afterglow = 0.0;
	env.night_glow = 0.0;
	env.fog_far = 1400.0;
	env.haze_enabled = 0.0;
	env.exposure = 1.0;
	return env;
}

fn anime_safe_pow(x: f32, p: f32) -> f32 {
	if (x <= 0.0) {
		return 0.0;
	}
	return pow(x, p);
}

fn anime_safe_norm(v: vec3<f32>, fallback: vec3<f32>) -> vec3<f32> {
	let l2 = dot(v, v);
	if (l2 > 1e-10) {
		return v / sqrt(l2);
	}
	return fallback;
}

fn anime_linear_to_srgb_scalar(c: f32) -> f32 {
	let x = clamp(c, 0.0, 1.0);
	if (x <= 0.0031308) {
		return 12.92 * x;
	}
	return 1.055 * pow(x, 1.0 / 2.4) - 0.055;
}

fn anime_linear_to_srgb(rgb: vec3<f32>) -> vec3<f32> {
	return vec3<f32>(
		anime_linear_to_srgb_scalar(rgb.x),
		anime_linear_to_srgb_scalar(rgb.y),
		anime_linear_to_srgb_scalar(rgb.z),
	);
}

fn anime_unpack_sub_tag(raw_tag: f32) -> f32 {
	let kind = floor(raw_tag * 0.125 + 0.001);
	return clamp(raw_tag - kind * 8.0, 0.0, 7.0);
}

fn anime_unpack_wet_flag(raw_tag: f32) -> f32 {
	let kind = floor(raw_tag * 0.125 + 0.001);
	return clamp(raw_tag - kind * 8.0, 0.0, 1.0);
}

fn anime_unpack_kind(raw_tag: f32) -> i32 {
	return clamp(i32(floor(raw_tag * 0.125 + 0.001)), 0, 4);
}

fn anime_hash21(p: vec2<f32>) -> f32 {
	var p3 = fract(vec3<f32>(p.x, p.y, p.x) * 0.1031);
	p3 = p3 + dot(p3, vec3<f32>(p3.y + 33.33, p3.z + 33.33, p3.x + 33.33));
	return fract((p3.x + p3.y) * p3.z);
}

fn anime_vnoise(p: vec2<f32>) -> f32 {
	let i = floor(p);
	let f = fract(p);
	let u = f * f * (3.0 - 2.0 * f);
	let a = anime_hash21(i);
	let b = anime_hash21(i + vec2<f32>(1.0, 0.0));
	let c = anime_hash21(i + vec2<f32>(0.0, 1.0));
	let d = anime_hash21(i + vec2<f32>(1.0, 1.0));
	return mix(mix(a, b, u.x), mix(c, d, u.x), u.y);
}

fn anime_fbm3(p_in: vec2<f32>) -> f32 {
	var v = 0.0;
	var p = p_in;
	var a = 0.52;
	for (var i: i32 = 0; i < 3; i = i + 1) {
		v = v + anime_vnoise(p) * a;
		p = p * 2.07 + vec2<f32>(13.7, 7.9);
		a = a * 0.5;
	}
	return v;
}

// Triplanar 2D world coordinates so gouache brush strokes never stretch on box-mapped meshes.
fn anime_world_uv(world_pos: vec3<f32>, geom_n: vec3<f32>) -> vec2<f32> {
	let an = abs(geom_n);
	if (an.y >= an.x && an.y >= an.z) {
		return world_pos.xz;
	}
	if (an.x >= an.z) {
		return vec2<f32>(world_pos.z, world_pos.y);
	}
	return world_pos.xy;
}

// Poster-color pigment curve: enriches midtone saturation and lifts muddy darks with titanium-white chalkiness.
fn anime_gouache_pigment(c_in: vec3<f32>, sat_boost: f32) -> vec3<f32> {
	let luma = dot(c_in, vec3<f32>(0.2126, 0.7152, 0.0722));
	let sat = mix(vec3<f32>(luma, luma, luma), c_in, sat_boost);
	return clamp(sat * 0.94 + vec3<f32>(0.012, 0.013, 0.020), vec3<f32>(0.0), vec3<f32>(1.2));
}

// Twin parallel diagonal white/sky glass highlight bands (one wide + one thin), Nyquist-band-limited at distance.
fn anime_glass_bands(x: f32, fw: f32) -> f32 {
	let fade = 1.0 - smoothstep(0.14, 0.36, fw);
	if (fade <= 0.001) {
		return 0.0;
	}
	let f = fract(x);
	let w = clamp(fw * 1.25, 0.006, 0.10);
	let b1 = smoothstep(0.18 - w, 0.18 + w, f) * (1.0 - smoothstep(0.40 - w, 0.40 + w, f)) * (1.0 - smoothstep(1.0 - w, 1.0, f));
	let b2 = smoothstep(0.49 - w, 0.49 + w, f) * (1.0 - smoothstep(0.56 - w, 0.56 + w, f));
	return max(b1, b2) * fade;
}

// Quantizes continuous 3D point/spot/room light pools into 2-3 painted airbrush + gouache bands.
fn anime_posterize_light_pool(local_lit: vec3<f32>, brush_jitter: f32) -> vec3<f32> {
	let lum = max(local_lit.r, max(local_lit.g, local_lit.b));
	if (lum <= 0.0005) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let hue = local_lit / lum;
	let j = lum * (1.0 + (brush_jitter - 0.5) * 0.18);
	let b1 = smoothstep(0.025, 0.075, j) * 0.16;
	let b2 = smoothstep(0.14, 0.24, j) * 0.34;
	let b3 = smoothstep(0.42, 0.62, j) * 0.58;
	let soft_carry = lum * 0.32;
	return hue * (b1 + b2 + b3 + soft_carry);
}

// Layered 80s background-art aerial perspective haze (cerulean by day, rose-violet at dusk, deep cobalt at night).
fn anime_apply_layered_haze(lit: vec3<f32>, dist: f32, view_dir: vec3<f32>, env: AnimeEnv) -> vec3<f32> {
	if (env.haze_enabled <= 0.5) {
		return lit;
	}
	let night_t = clamp(env.night_glow / 1.25, 0.0, 1.0);
	let afterglow = clamp(env.afterglow, 0.0, 1.0);
	var fog_far = env.fog_far;
	if (fog_far <= 0.0) {
		fog_far = 1400.0;
	}
	let raw_t = clamp((dist - 75.0) / max(fog_far * 0.58 - 75.0, 120.0), 0.0, 0.84);
	let layered_t = mix(raw_t, floor(raw_t * 6.0 + 0.35) / 6.0, 0.14);

	let ray = -anime_safe_norm(view_dir, vec3<f32>(0.0, 0.0, 1.0));
	let fallback_sun = anime_safe_norm(env.sun_dir, vec3<f32>(0.0, 1.0, 0.0));
	let sun_d = anime_safe_norm(env.scatter_sun_dir, fallback_sun);
	let scatter = anime_safe_pow(max(dot(ray, sun_d), 0.0), 3.2) * 0.62 * max(env.glow_strength, 0.0);

	let day_haze = mix(env.fog_color, vec3<f32>(0.22, 0.50, 0.92), 0.58 * (1.0 - night_t));
	let dusk_haze = mix(day_haze, env.rose_color * 0.78 + vec3<f32>(0.10, 0.07, 0.24), clamp(afterglow * 0.62, 0.0, 0.65));
	let night_haze = mix(dusk_haze, vec3<f32>(0.024, 0.046, 0.145) + env.fog_color * 0.35, night_t * 0.78);
	let haze_col = night_haze + env.glow_color * scatter;

	let lit_peak = max(lit.r, max(lit.g, lit.b));
	let keep_em = smoothstep(0.45, 1.15, lit_peak) * night_t * 0.55;
	return mix(lit, haze_col, layered_t * (1.0 - keep_em));
}

// High-saturation soft-shoulder anime tonemapper: preserves vivid poster-color primaries above 0.72 without ACES gray-out.
fn anime_tonemap_srgb(hdr_in: vec3<f32>) -> vec3<f32> {
	let x = max(hdr_in, vec3<f32>(0.0, 0.0, 0.0));
	let mapped = (x * (1.0 + x * 0.18)) / (1.0 + x * 0.88);
	return anime_linear_to_srgb(clamp(mapped, vec3<f32>(0.0), vec3<f32>(1.0)));
}

fn shade_anime_surface_filtered(
	in: AnimeSurfaceInput,
	env: AnimeEnv,
	wuv_fw: f32,
	band_fw: f32,
) -> vec4<f32> {
	let kind = anime_unpack_kind(in.raw_tag);
	let is_cel = (kind == 3);
	let is_foliage = (kind == 2);
	let is_ground = (kind == 1);
	let is_luminous = (kind == 4);

	let geom_n = anime_safe_norm(in.geom_normal, vec3<f32>(0.0, 1.0, 0.0));
	let view_dir = anime_safe_norm(in.view_dir, vec3<f32>(0.0, 0.0, 1.0));
	let night_t = clamp(env.night_glow / 1.25, 0.0, 1.0);
	let afterglow = clamp(env.afterglow, 0.0, 1.0);
	let detail_fade = 1.0 - smoothstep(42.0, 155.0, in.dist);

	let wuv = anime_world_uv(in.world_pos, geom_n);
	let eff_wuv_fw = max(wuv_fw, 0.0);

	var brush_str = 0.5;
	var brush_med = 0.5;
	var paper_tooth = 0.0;
	var albedo = anime_gouache_pigment(in.base_color, select(1.24, 1.32, is_cel));

	// Track 1: Hand-painted Gouache Background surface brushwork (skipped on cel/luminous tracks & far surfaces).
	if (!is_cel && !is_luminous) {
		if (detail_fade > 0.001) {
			let streak_aa = (1.0 - smoothstep(0.055, 0.160, eff_wuv_fw)) * detail_fade;
			if (streak_aa > 0.001) {
				let rot_uv = vec2<f32>(wuv.x * 0.74 + wuv.y * 0.67, -wuv.x * 0.67 + wuv.y * 0.74);
				brush_str = mix(0.5, anime_vnoise(vec2<f32>(rot_uv.x * 5.8, rot_uv.y * 0.72)), streak_aa);
			}
			let med_aa = (1.0 - smoothstep(0.35, 1.10, eff_wuv_fw)) * detail_fade;
			if (med_aa > 0.001) {
				brush_med = mix(0.5, anime_fbm3(wuv * 0.42), med_aa);
			}
			let tooth_aa = (1.0 - smoothstep(0.024, 0.070, eff_wuv_fw)) * detail_fade;
			if (tooth_aa > 0.001) {
				paper_tooth = (anime_vnoise(wuv * 11.5) - 0.5) * tooth_aa;
			}
		}

		if (is_ground) {
			let wash_aa = 1.0 - smoothstep(1.6, 3.8, eff_wuv_fw);
			var big_wash = 0.48;
			if (wash_aa > 0.001) {
				big_wash = mix(0.48, anime_fbm3(in.world_pos.xz * 0.085 + vec2<f32>(3.1, 7.4)), wash_aa);
			}
			let damp_tint = albedo * vec3<f32>(0.74, 0.74, 0.90);
			let sun_warm_wash = albedo * vec3<f32>(1.10, 1.04, 0.94) + vec3<f32>(0.018, 0.010, 0.0);
			albedo = mix(albedo, damp_tint, smoothstep(0.47, 0.70, big_wash) * 0.52);
			albedo = mix(albedo, sun_warm_wash, (1.0 - smoothstep(0.28, 0.50, big_wash)) * 0.42 * (1.0 - in.damp * 0.6));
			albedo = albedo * (1.0 + (brush_str - 0.5) * 0.08 + paper_tooth * 0.045);
		} else if (is_foliage) {
			let leaf_aa = 1.0 - smoothstep(0.14, 0.42, eff_wuv_fw);
			if (leaf_aa > 0.001) {
				let leaf_dab = mix(0.48, anime_fbm3(wuv * 1.65 + vec2<f32>(in.world_pos.y * 0.7, 2.3)), leaf_aa);
				let dab_hi = smoothstep(0.52, 0.60, leaf_dab);
				let dab_lo = 1.0 - smoothstep(0.36, 0.45, leaf_dab);
				albedo = mix(albedo, albedo * vec3<f32>(1.22, 1.26, 0.82) + vec3<f32>(0.02, 0.035, 0.0), dab_hi * 0.55);
				albedo = mix(albedo, albedo * vec3<f32>(0.55, 0.72, 0.88), dab_lo * 0.50);
			}
		} else if (detail_fade > 0.001) {
			let is_vert = step(abs(geom_n.y), 0.55);
			let drip_aa = (1.0 - smoothstep(0.16, 0.48, eff_wuv_fw)) * detail_fade * is_vert;
			if (drip_aa > 0.001) {
				let rain_drip = anime_vnoise(vec2<f32>(wuv.x * 1.45, in.world_pos.y * 0.24) + vec2<f32>(4.2, 1.7));
				let stain_mask = smoothstep(0.54, 0.76, rain_drip) * drip_aa;
				albedo = mix(albedo, albedo * vec3<f32>(0.78, 0.77, 0.90), stain_mask * 0.34);
			}
			let stroke = (brush_str - 0.5) * 0.11 + (brush_med - 0.5) * 0.08 + paper_tooth * 0.04;
			albedo = albedo * (1.0 + stroke);
		}
	}

	if (in.damp > 0.01) {
		albedo = mix(albedo, albedo * vec3<f32>(0.64, 0.68, 0.84), clamp(in.damp, 0.0, 1.0) * 0.52);
	}

	let to_key = anime_safe_norm(env.sun_dir, vec3<f32>(0.0, 1.0, 0.0));
	let key_col = max(env.sun_color, vec3<f32>(0.0));
	let key_int = clamp(max(key_col.r, max(key_col.g, key_col.b)) * 1.35, 0.35, 1.85);

	let ndl_raw = dot(geom_n, to_key);
	let hemi = clamp(geom_n.y * 0.5 + 0.5, 0.0, 1.0);
	let occ = clamp(in.ambient_occ, 0.15, 1.0);
	let eff_shadow = clamp(in.shadow_vis, 0.0, 1.0);
	let mat_metal = clamp(in.metallic, 0.0, 1.0);
	let mat_rough = clamp(in.roughness, 0.04, 1.0);

	let day_shadow_tint = mix(
		vec3<f32>(0.36, 0.49, 0.86),
		vec3<f32>(0.38, 0.31, 0.76),
		afterglow,
	);
	let night_shadow_tint = vec3<f32>(0.10, 0.17, 0.44);
	let shadow_tint = mix(day_shadow_tint, night_shadow_tint, night_t);

	let day_lit_tint = mix(
		vec3<f32>(1.10, 1.05, 0.95),
		vec3<f32>(1.24, 0.90, 0.68),
		afterglow * 0.82,
	);
	let night_lit_tint = vec3<f32>(0.24, 0.36, 0.76);
	let lit_tint = mix(day_lit_tint, night_lit_tint, night_t);

	let sky_bounce = (max(env.hemi_sky, vec3<f32>(0.0)) * (0.30 + 0.55 * hemi) + vec3<f32>(0.020, 0.040, 0.105) * (1.0 - night_t * 0.35)) * occ;
	let shadow_rgb = albedo * (shadow_tint * (0.68 + 0.32 * hemi) * occ + sky_bounce * 0.38) +
		vec3<f32>(0.008, 0.016, 0.048) * (1.0 - eff_shadow) * (0.4 + 0.6 * night_t);
	let mid_rgb = mix(shadow_rgb, albedo * lit_tint, 0.46);
	let bright_rgb = albedo * (lit_tint * clamp(0.75 + key_int * 0.24, 0.55, 1.32) + key_col * 0.14 * (1.0 - night_t * 0.6));

	var surface_rgb = shadow_rgb;

	if (is_cel) {
		// Track 2: 1980s Cel-Paint — crisp 3-band flat paint with 1px derivative antialiasing.
		let cel_signal = clamp(ndl_raw * 0.62 + 0.38, 0.0, 1.0) * mix(0.22, 1.0, eff_shadow) * occ;
		let fw = clamp(max(band_fw, 0.0) * 1.15, 0.010, 0.075);
		let band1 = smoothstep(0.32 - fw, 0.32 + fw, cel_signal);
		let band2 = smoothstep(0.56 - fw, 0.56 + fw, cel_signal);
		surface_rgb = mix(shadow_rgb, mid_rgb, band1);
		surface_rgb = mix(surface_rgb, bright_rgb, band2);

		let half_v = anime_safe_norm(to_key + view_dir, geom_n);
		let ndh = max(dot(geom_n, half_v), 0.0);
		let spec_pow = mix(42.0, 14.0, mat_rough);
		let spec_val = anime_safe_pow(ndh, spec_pow) * eff_shadow * (1.0 - mat_rough * 0.55);
		let spec_band = smoothstep(0.46 - fw, 0.46 + fw, spec_val);
		let spec_col = mix(vec3<f32>(1.0, 0.98, 0.92), key_col * 0.6 + vec3<f32>(0.55), 0.35);
		surface_rgb = surface_rgb + spec_col * (spec_band * (0.34 + 0.30 * mat_metal));

		let fres = 1.0 - clamp(dot(geom_n, view_dir), 0.0, 1.0);
		let backlit = clamp(-ndl_raw * 0.5 + 0.55, 0.0, 1.0);
		let rim_val = fres * fres * (0.55 + 0.45 * backlit) * (0.35 + 0.65 * eff_shadow);
		let rim_band = smoothstep(0.56 - fw, 0.56 + fw, rim_val);
		let rim_tint = mix(vec3<f32>(0.82, 0.90, 1.05), vec3<f32>(1.15, 0.78, 0.52), afterglow);
		surface_rgb = surface_rgb + rim_tint * (rim_band * 0.24);
	} else {
		let brush_edge = (brush_str - 0.5) * 0.15 + (brush_med - 0.5) * 0.11;
		let g_signal = clamp((ndl_raw * 0.58 + 0.42) * mix(0.24, 1.0, eff_shadow) * occ + brush_edge, 0.0, 1.0);
		let b1 = smoothstep(0.28, 0.40, g_signal);
		let b2 = smoothstep(0.52, 0.66, g_signal);
		surface_rgb = mix(shadow_rgb, mid_rgb, b1);
		surface_rgb = mix(surface_rgb, bright_rgb, b2);

		if (mat_metal > 0.35 || mat_rough < 0.28) {
			let half_v = anime_safe_norm(to_key + view_dir, geom_n);
			let ndh = max(dot(geom_n, half_v), 0.0);
			let gloss_band = smoothstep(0.76, 0.83, ndh) * eff_shadow;
			surface_rgb = surface_rgb + mix(vec3<f32>(0.85, 0.92, 1.0), key_col, 0.4) * (gloss_band * 0.28);
		}
	}

	let warm_local = max(in.local_lights, vec3<f32>(0.0)) * mix(vec3<f32>(1.0), vec3<f32>(1.14, 0.94, 0.74), night_t * 0.65);
	let warm_em = max(in.emissive, vec3<f32>(0.0)) * mix(vec3<f32>(1.0), vec3<f32>(1.16, 0.92, 0.70), night_t * 0.55);
	let painted_local = anime_posterize_light_pool(warm_local, brush_str);
	var lit = surface_rgb + painted_local * 1.18 + warm_em * 1.24;

	lit = anime_apply_layered_haze(lit, in.dist, view_dir, env);

	let exposed = lit * max(env.exposure, 0.0);
	let srgb = anime_tonemap_srgb(exposed);
	let hdr_carry = min(max(exposed - vec3<f32>(1.05, 1.05, 1.05), vec3<f32>(0.0)) * 0.36, vec3<f32>(0.85));
	return vec4<f32>(srgb + hdr_carry, 1.0);
}

fn shade_anime_surface_env(
	in: AnimeSurfaceInput,
	env: AnimeEnv,
	band_fw_hint: f32,
) -> vec4<f32> {
	let geom_n = anime_safe_norm(in.geom_normal, vec3<f32>(0.0, 1.0, 0.0));
	let wuv = anime_world_uv(in.world_pos, geom_n);
	let wuv_fw = max(abs(dpdx(wuv.x)) + abs(dpdy(wuv.x)), abs(dpdx(wuv.y)) + abs(dpdy(wuv.y)));
	var band_fw = band_fw_hint;
	if (band_fw < 0.0) {
		let ndl_p = dot(geom_n, anime_safe_norm(env.sun_dir, vec3<f32>(0.0, 1.0, 0.0)));
		band_fw = abs(dpdx(ndl_p)) + abs(dpdy(ndl_p));
	}
	return shade_anime_surface_filtered(in, env, wuv_fw, band_fw);
}
`

// AnimeEnv configures the directional key light, sky hemisphere bounce, day/dusk/night palette shifts,
// layered background-art aerial haze, and linear exposure for [EvaluateAnimeSurface], matching `struct AnimeEnv`
// in [AnimeSurfaceWGSL].
type AnimeEnv struct {
	// SunDir points from the surface toward the directional key light (sun or moon); normalized on evaluation.
	SunDir math3d.Vec3
	// SunColor is the linear RGB radiance of the directional key light.
	SunColor math3d.Vec3
	// HemiSky is the linear RGB upper-hemisphere sky bounce color.
	HemiSky math3d.Vec3
	// FogColor is the linear RGB base horizon fog color.
	FogColor math3d.Vec3
	// RoseColor is the linear RGB twilight rose-violet horizon tint blended during Afterglow.
	RoseColor math3d.Vec3
	// GlowColor is the linear RGB forward-scattering solar/horizon glow tint.
	GlowColor math3d.Vec3
	// GlowStrength scales forward-scattering solar glow in layered aerial haze (>= 0).
	GlowStrength float32
	// ScatterSunDir points toward the atmospheric forward-scatter lobe; when zero, SunDir is used.
	ScatterSunDir math3d.Vec3
	// Afterglow blends daytime cerulean shadows and lit flats toward sunset violet/amber in [0, 1].
	Afterglow float32
	// NightGlow is the nocturnal emissive scale (night factor = clamp(NightGlow / 1.25, 0, 1)).
	NightGlow float32
	// FogFar is the reference far distance in world units for layered aerial haze (<= 0 defaults to 1400).
	FogFar float32
	// HazeEnabled enables layered 80s background-art aerial perspective haze starting beyond 75 world units.
	HazeEnabled bool
	// Exposure scales linear lit radiance before [AnimeTonemapSRGB] (>= 0; negative or non-finite values become 0).
	Exposure float32
}

// DefaultAnimeEnv returns balanced daytime 1980s gouache + cel shading environment settings with exposure 1.0.
func DefaultAnimeEnv() AnimeEnv {
	sun := math3d.Vec3{X: 0.42, Y: 0.78, Z: 0.46}.Norm()
	return AnimeEnv{
		SunDir:        sun,
		SunColor:      math3d.Vec3{X: 1.05, Y: 0.98, Z: 0.88},
		HemiSky:       math3d.Vec3{X: 0.32, Y: 0.46, Z: 0.78},
		FogColor:      math3d.Vec3{X: 0.52, Y: 0.68, Z: 0.92},
		RoseColor:     math3d.Vec3{X: 0.78, Y: 0.42, Z: 0.56},
		GlowColor:     math3d.Vec3{X: 1.0, Y: 0.78, Z: 0.48},
		ScatterSunDir: sun,
		FogFar:        1400.0,
		Exposure:      1.0,
	}
}

// AnimeSurfaceInput supplies per-fragment surface, shadow, wetness, local-light, and filter-width inputs
// to [EvaluateAnimeSurface], matching `struct AnimeSurfaceInput` in [AnimeSurfaceWGSL].
type AnimeSurfaceInput struct {
	WorldPos           math3d.Vec3
	GeomNormal         math3d.Vec3
	ViewDir            math3d.Vec3
	Dist               float32
	BaseColor          math3d.Vec3
	Metallic           float32
	Roughness          float32
	CustomTag          float32 // packed via [PackAnimeCustomTag]
	ShadowVis          float32 // directional shadow visibility in [0, 1]
	AmbientOcc         float32 // ambient/structural occlusion in [0, 1] (clamped to >= 0.15)
	Damp               float32 // rain wetness darkening in [0, 1]
	Puddle             float32 // standing puddle factor in [0, 1]
	LocalLights        math3d.Vec3
	Emissive           math3d.Vec3
	WorldUVFilterWidth float32 // screen-space derivative width of AnimeWorldUV (>= 0)
	BandFilterWidth    float32 // screen-space derivative width hint for 1px cel-band antialiasing (>= 0)
}

// AnimeWorldUV returns the dominant-axis triplanar 2D world coordinates at worldPos for geometric normal geomN,
// matching `anime_world_uv` in [AnimeSurfaceWGSL].
func AnimeWorldUV(worldPos, geomN math3d.Vec3) math3d.Vec2 {
	ax := animeAbs(geomN.X)
	ay := animeAbs(geomN.Y)
	az := animeAbs(geomN.Z)
	if ay >= ax && ay >= az {
		return math3d.Vec2{X: worldPos.X, Y: worldPos.Z}
	}
	if ax >= az {
		return math3d.Vec2{X: worldPos.Z, Y: worldPos.Y}
	}
	return math3d.Vec2{X: worldPos.X, Y: worldPos.Y}
}

// AnimeGouachePigment evaluates the poster-color pigment saturation boost and titanium-white dark-floor lift
// matching `anime_gouache_pigment` in [AnimeSurfaceWGSL].
func AnimeGouachePigment(c math3d.Vec3, satBoost float32) math3d.Vec3 {
	luma := c.X*0.2126 + c.Y*0.7152 + c.Z*0.0722
	sat := math3d.Vec3{
		X: luma + (c.X-luma)*satBoost,
		Y: luma + (c.Y-luma)*satBoost,
		Z: luma + (c.Z-luma)*satBoost,
	}
	return math3d.Vec3{
		X: clampRange(sat.X*0.94+0.012, 0, 1.2),
		Y: clampRange(sat.Y*0.94+0.013, 0, 1.2),
		Z: clampRange(sat.Z*0.94+0.020, 0, 1.2),
	}
}

// AnimeGlassBands evaluates the twin parallel diagonal glass highlight bands (band-limited by derivative width fw)
// matching `anime_glass_bands` in [AnimeSurfaceWGSL].
func AnimeGlassBands(x, fw float32) float32 {
	fade := 1.0 - animeSmoothstep(0.14, 0.36, fw)
	if fade <= 0.001 {
		return 0
	}
	f := animeFract(x)
	w := clampRange(fw*1.25, 0.006, 0.10)
	b1 := animeSmoothstep(0.18-w, 0.18+w, f) * (1.0 - animeSmoothstep(0.40-w, 0.40+w, f)) * (1.0 - animeSmoothstep(1.0-w, 1.0, f))
	b2 := animeSmoothstep(0.49-w, 0.49+w, f) * (1.0 - animeSmoothstep(0.56-w, 0.56+w, f))
	return max(b1, b2) * fade
}

// AnimePosterizeLightPool quantizes continuous linear RGB local lighting into 2-3 painted airbrush + gouache bands,
// matching `anime_posterize_light_pool` in [AnimeSurfaceWGSL].
func AnimePosterizeLightPool(localLit math3d.Vec3, brushJitter float32) math3d.Vec3 {
	lum := max(localLit.X, max(localLit.Y, localLit.Z))
	if lum <= 0.0005 {
		return math3d.Vec3{}
	}
	hue := localLit.Scale(1.0 / lum)
	j := lum * (1.0 + (brushJitter-0.5)*0.18)
	b1 := animeSmoothstep(0.025, 0.075, j) * 0.16
	b2 := animeSmoothstep(0.14, 0.24, j) * 0.34
	b3 := animeSmoothstep(0.42, 0.62, j) * 0.58
	softCarry := lum * 0.32
	return hue.Scale(b1 + b2 + b3 + softCarry)
}

// AnimeApplyLayeredHaze blends stepped 1980s background-art aerial perspective haze onto linear lit radiance
// while preserving intense nocturnal lights, matching `anime_apply_layered_haze` in [AnimeSurfaceWGSL].
func AnimeApplyLayeredHaze(lit math3d.Vec3, dist float32, viewDir math3d.Vec3, env AnimeEnv) math3d.Vec3 {
	if !env.HazeEnabled {
		return lit
	}
	nightT := clamp01(env.NightGlow / 1.25)
	afterglow := clamp01(env.Afterglow)
	fogFar := env.FogFar
	if fogFar <= 0 {
		fogFar = 1400.0
	}
	rawT := clampRange((dist-75.0)/max(fogFar*0.58-75.0, 120.0), 0.0, 0.84)
	stepped := float32(math.Floor(float64(rawT*6.0+0.35))) / 6.0
	layeredT := animeMix(rawT, stepped, 0.14)

	ray := animeSafeNorm(viewDir, math3d.Vec3{Z: 1}).Scale(-1)
	fallbackSun := animeSafeNorm(env.SunDir, math3d.Vec3{Y: 1})
	sunD := animeSafeNorm(env.ScatterSunDir, fallbackSun)
	scatter := animeSafePow(max(ray.Dot(sunD), 0), 3.2) * 0.62 * max(env.GlowStrength, 0)

	dayHaze := mixVec3(env.FogColor, math3d.Vec3{X: 0.22, Y: 0.50, Z: 0.92}, 0.58*(1.0-nightT))
	duskTarget := env.RoseColor.Scale(0.78).Add(math3d.Vec3{X: 0.10, Y: 0.07, Z: 0.24})
	duskHaze := mixVec3(dayHaze, duskTarget, clampRange(afterglow*0.62, 0, 0.65))
	nightTarget := math3d.Vec3{X: 0.024, Y: 0.046, Z: 0.145}.Add(env.FogColor.Scale(0.35))
	nightHaze := mixVec3(duskHaze, nightTarget, nightT*0.78)
	hazeCol := nightHaze.Add(env.GlowColor.Scale(scatter))

	litPeak := max(lit.X, max(lit.Y, lit.Z))
	keepEm := animeSmoothstep(0.45, 1.15, litPeak) * nightT * 0.55
	return mixVec3(lit, hazeCol, layeredT*(1.0-keepEm))
}

// AnimeTonemapSRGB applies the high-saturation soft-shoulder anime tone-mapping curve and IEC 61966-2-1
// linear-to-sRGB encoding, matching `anime_tonemap_srgb` in [AnimeSurfaceWGSL].
func AnimeTonemapSRGB(hdr math3d.Vec3) math3d.Vec3 {
	mapChan := func(v float32) float32 {
		if !(v > 0) {
			return 0
		}
		if isInf32(v) {
			return 1
		}
		m := (v * (1.0 + v*0.18)) / (1.0 + v*0.88)
		return clamp01(m)
	}
	return LinearToSRGB(math3d.Vec3{
		X: mapChan(hdr.X),
		Y: mapChan(hdr.Y),
		Z: mapChan(hdr.Z),
	})
}

// EvaluateAnimeSurface is the pure-Go CPU reference implementation of `shade_anime_surface_filtered` in
// [AnimeSurfaceWGSL] across all five [AnimeMaterialKind] tracks, returning sRGB + HDR halation carry in RGB
// and `1.0` in alpha.
func EvaluateAnimeSurface(in AnimeSurfaceInput, env AnimeEnv) [4]float32 {
	kind, _ := UnpackAnimeCustomTag(in.CustomTag)
	isCel := kind == AnimeKindCelSubject
	isFoliage := kind == AnimeKindGouacheFoliage
	isGround := kind == AnimeKindGouacheGround
	isLuminous := kind == AnimeKindLuminous

	geomN := animeSafeNorm(in.GeomNormal, math3d.Vec3{Y: 1})
	viewDir := animeSafeNorm(in.ViewDir, math3d.Vec3{Z: 1})
	nightT := clamp01(env.NightGlow / 1.25)
	afterglow := clamp01(env.Afterglow)
	detailFade := 1.0 - animeSmoothstep(42.0, 155.0, in.Dist)

	wuv := AnimeWorldUV(in.WorldPos, geomN)
	effWuvFW := max(in.WorldUVFilterWidth, 0)

	brushStr := float32(0.5)
	brushMed := float32(0.5)
	paperTooth := float32(0.0)
	satBoost := float32(1.24)
	if isCel {
		satBoost = 1.32
	}
	albedo := AnimeGouachePigment(in.BaseColor, satBoost)

	if !isCel && !isLuminous {
		if detailFade > 0.001 {
			streakAA := (1.0 - animeSmoothstep(0.055, 0.160, effWuvFW)) * detailFade
			if streakAA > 0.001 {
				rotUV := math3d.Vec2{
					X: wuv.X*0.74 + wuv.Y*0.67,
					Y: -wuv.X*0.67 + wuv.Y*0.74,
				}
				brushStr = animeMix(0.5, animeVNoise(math3d.Vec2{X: rotUV.X * 5.8, Y: rotUV.Y * 0.72}), streakAA)
			}
			medAA := (1.0 - animeSmoothstep(0.35, 1.10, effWuvFW)) * detailFade
			if medAA > 0.001 {
				brushMed = animeMix(0.5, animeFBM3(math3d.Vec2{X: wuv.X * 0.42, Y: wuv.Y * 0.42}), medAA)
			}
			toothAA := (1.0 - animeSmoothstep(0.024, 0.070, effWuvFW)) * detailFade
			if toothAA > 0.001 {
				paperTooth = (animeVNoise(math3d.Vec2{X: wuv.X * 11.5, Y: wuv.Y * 11.5}) - 0.5) * toothAA
			}
		}

		if isGround {
			washAA := 1.0 - animeSmoothstep(1.6, 3.8, effWuvFW)
			bigWash := float32(0.48)
			if washAA > 0.001 {
				bigWash = animeMix(0.48, animeFBM3(math3d.Vec2{
					X: in.WorldPos.X*0.085 + 3.1,
					Y: in.WorldPos.Z*0.085 + 7.4,
				}), washAA)
			}
			dampTint := animeMulVec3(albedo, math3d.Vec3{X: 0.74, Y: 0.74, Z: 0.90})
			sunWarmWash := animeMulVec3(albedo, math3d.Vec3{X: 1.10, Y: 1.04, Z: 0.94}).Add(math3d.Vec3{X: 0.018, Y: 0.010, Z: 0.0})
			albedo = mixVec3(albedo, dampTint, animeSmoothstep(0.47, 0.70, bigWash)*0.52)
			albedo = mixVec3(albedo, sunWarmWash, (1.0-animeSmoothstep(0.28, 0.50, bigWash))*0.42*(1.0-in.Damp*0.6))
			albedo = albedo.Scale(1.0 + (brushStr-0.5)*0.08 + paperTooth*0.045)
		} else if isFoliage {
			leafAA := 1.0 - animeSmoothstep(0.14, 0.42, effWuvFW)
			if leafAA > 0.001 {
				leafDab := animeMix(0.48, animeFBM3(math3d.Vec2{
					X: wuv.X*1.65 + in.WorldPos.Y*0.7,
					Y: wuv.Y*1.65 + 2.3,
				}), leafAA)
				dabHi := animeSmoothstep(0.52, 0.60, leafDab)
				dabLo := 1.0 - animeSmoothstep(0.36, 0.45, leafDab)
				hiCol := animeMulVec3(albedo, math3d.Vec3{X: 1.22, Y: 1.26, Z: 0.82}).Add(math3d.Vec3{X: 0.02, Y: 0.035, Z: 0.0})
				loCol := animeMulVec3(albedo, math3d.Vec3{X: 0.55, Y: 0.72, Z: 0.88})
				albedo = mixVec3(albedo, hiCol, dabHi*0.55)
				albedo = mixVec3(albedo, loCol, dabLo*0.50)
			}
		} else if detailFade > 0.001 {
			isVert := float32(0.0)
			if animeAbs(geomN.Y) <= 0.55 {
				isVert = 1.0
			}
			dripAA := (1.0 - animeSmoothstep(0.16, 0.48, effWuvFW)) * detailFade * isVert
			if dripAA > 0.001 {
				rainDrip := animeVNoise(math3d.Vec2{
					X: wuv.X*1.45 + 4.2,
					Y: in.WorldPos.Y*0.24 + 1.7,
				})
				stainMask := animeSmoothstep(0.54, 0.76, rainDrip) * dripAA
				albedo = mixVec3(albedo, animeMulVec3(albedo, math3d.Vec3{X: 0.78, Y: 0.77, Z: 0.90}), stainMask*0.34)
			}
			stroke := (brushStr-0.5)*0.11 + (brushMed-0.5)*0.08 + paperTooth*0.04
			albedo = albedo.Scale(1.0 + stroke)
		}
	}

	if in.Damp > 0.01 {
		albedo = mixVec3(albedo, animeMulVec3(albedo, math3d.Vec3{X: 0.64, Y: 0.68, Z: 0.84}), clamp01(in.Damp)*0.52)
	}

	toKey := animeSafeNorm(env.SunDir, math3d.Vec3{Y: 1})
	keyCol := animeMaxVec3Zero(env.SunColor)
	keyInt := clampRange(max(keyCol.X, max(keyCol.Y, keyCol.Z))*1.35, 0.35, 1.85)

	ndlRaw := geomN.Dot(toKey)
	hemi := clamp01(geomN.Y*0.5 + 0.5)
	occ := clampRange(in.AmbientOcc, 0.15, 1.0)
	effShadow := clamp01(in.ShadowVis)
	matMetal := clamp01(in.Metallic)
	matRough := clampRange(in.Roughness, 0.04, 1.0)

	dayShadowTint := mixVec3(
		math3d.Vec3{X: 0.36, Y: 0.49, Z: 0.86},
		math3d.Vec3{X: 0.38, Y: 0.31, Z: 0.76},
		afterglow,
	)
	shadowTint := mixVec3(dayShadowTint, math3d.Vec3{X: 0.10, Y: 0.17, Z: 0.44}, nightT)

	dayLitTint := mixVec3(
		math3d.Vec3{X: 1.10, Y: 1.05, Z: 0.95},
		math3d.Vec3{X: 1.24, Y: 0.90, Z: 0.68},
		afterglow*0.82,
	)
	litTint := mixVec3(dayLitTint, math3d.Vec3{X: 0.24, Y: 0.36, Z: 0.76}, nightT)

	skyBounce := animeMaxVec3Zero(env.HemiSky).Scale(0.30 + 0.55*hemi).
		Add(math3d.Vec3{X: 0.020, Y: 0.040, Z: 0.105}.Scale(1.0 - nightT*0.35)).
		Scale(occ)
	shadowRGB := animeMulVec3(albedo, shadowTint.Scale((0.68+0.32*hemi)*occ).Add(skyBounce.Scale(0.38))).
		Add(math3d.Vec3{X: 0.008, Y: 0.016, Z: 0.048}.Scale((1.0 - effShadow) * (0.4 + 0.6*nightT)))
	midRGB := mixVec3(shadowRGB, animeMulVec3(albedo, litTint), 0.46)
	brightRGB := animeMulVec3(albedo, litTint.Scale(clampRange(0.75+keyInt*0.24, 0.55, 1.32)).Add(keyCol.Scale(0.14*(1.0-nightT*0.6))))

	var surfaceRGB math3d.Vec3
	if isCel {
		celSignal := clamp01(ndlRaw*0.62+0.38) * animeMix(0.22, 1.0, effShadow) * occ
		fw := clampRange(max(in.BandFilterWidth, 0)*1.15, 0.010, 0.075)
		band1 := animeSmoothstep(0.32-fw, 0.32+fw, celSignal)
		band2 := animeSmoothstep(0.56-fw, 0.56+fw, celSignal)
		surfaceRGB = mixVec3(shadowRGB, midRGB, band1)
		surfaceRGB = mixVec3(surfaceRGB, brightRGB, band2)

		halfV := animeSafeNorm(toKey.Add(viewDir), geomN)
		ndh := max(geomN.Dot(halfV), 0)
		specPow := animeMix(42.0, 14.0, matRough)
		specVal := animeSafePow(ndh, specPow) * effShadow * (1.0 - matRough*0.55)
		specBand := animeSmoothstep(0.46-fw, 0.46+fw, specVal)
		specCol := mixVec3(math3d.Vec3{X: 1.0, Y: 0.98, Z: 0.92}, keyCol.Scale(0.6).Add(math3d.Vec3{X: 0.55, Y: 0.55, Z: 0.55}), 0.35)
		surfaceRGB = surfaceRGB.Add(specCol.Scale(specBand * (0.34 + 0.30*matMetal)))

		fres := 1.0 - clamp01(geomN.Dot(viewDir))
		backlit := clamp01(-ndlRaw*0.5 + 0.55)
		rimVal := fres * fres * (0.55 + 0.45*backlit) * (0.35 + 0.65*effShadow)
		rimBand := animeSmoothstep(0.56-fw, 0.56+fw, rimVal)
		rimTint := mixVec3(math3d.Vec3{X: 0.82, Y: 0.90, Z: 1.05}, math3d.Vec3{X: 1.15, Y: 0.78, Z: 0.52}, afterglow)
		surfaceRGB = surfaceRGB.Add(rimTint.Scale(rimBand * 0.24))
	} else {
		brushEdge := (brushStr-0.5)*0.15 + (brushMed-0.5)*0.11
		gSignal := clamp01((ndlRaw*0.58+0.42)*animeMix(0.24, 1.0, effShadow)*occ + brushEdge)
		b1 := animeSmoothstep(0.28, 0.40, gSignal)
		b2 := animeSmoothstep(0.52, 0.66, gSignal)
		surfaceRGB = mixVec3(shadowRGB, midRGB, b1)
		surfaceRGB = mixVec3(surfaceRGB, brightRGB, b2)

		if matMetal > 0.35 || matRough < 0.28 {
			halfV := animeSafeNorm(toKey.Add(viewDir), geomN)
			ndh := max(geomN.Dot(halfV), 0)
			glossBand := animeSmoothstep(0.76, 0.83, ndh) * effShadow
			surfaceRGB = surfaceRGB.Add(mixVec3(math3d.Vec3{X: 0.85, Y: 0.92, Z: 1.0}, keyCol, 0.4).Scale(glossBand * 0.28))
		}
	}

	warmLocal := animeMulVec3(animeMaxVec3Zero(in.LocalLights), mixVec3(math3d.Vec3{X: 1, Y: 1, Z: 1}, math3d.Vec3{X: 1.14, Y: 0.94, Z: 0.74}, nightT*0.65))
	warmEm := animeMulVec3(animeMaxVec3Zero(in.Emissive), mixVec3(math3d.Vec3{X: 1, Y: 1, Z: 1}, math3d.Vec3{X: 1.16, Y: 0.92, Z: 0.70}, nightT*0.55))
	paintedLocal := AnimePosterizeLightPool(warmLocal, brushStr)
	lit := surfaceRGB.Add(paintedLocal.Scale(1.18)).Add(warmEm.Scale(1.24))

	lit = AnimeApplyLayeredHaze(lit, in.Dist, viewDir, env)

	expScale := env.Exposure
	if !finite(expScale) || expScale < 0 {
		expScale = 0
	}
	exposed := lit.Scale(expScale)
	srgb := AnimeTonemapSRGB(exposed)
	hdrCarry := math3d.Vec3{
		X: min(max(exposed.X-1.05, 0)*0.36, 0.85),
		Y: min(max(exposed.Y-1.05, 0)*0.36, 0.85),
		Z: min(max(exposed.Z-1.05, 0)*0.36, 0.85),
	}
	out := srgb.Add(hdrCarry)
	return [4]float32{out.X, out.Y, out.Z, 1.0}
}

func animeAbs(x float32) float32 {
	if x < 0 {
		return -x
	}
	return x
}

func animeFract(x float32) float32 {
	return x - float32(math.Floor(float64(x)))
}

func animeMix(a, b, t float32) float32 {
	return a + (b-a)*t
}

func animeSmoothstep(edge0, edge1, x float32) float32 {
	denom := edge1 - edge0
	if denom <= 1e-6 {
		if x >= edge1 {
			return 1
		}
		return 0
	}
	t := clamp01((x - edge0) / denom)
	return t * t * (3.0 - 2.0*t)
}

func animeSafePow(x, p float32) float32 {
	if !(x > 0) {
		return 0
	}
	return float32(math.Pow(float64(x), float64(p)))
}

func animeSafeNorm(v, fallback math3d.Vec3) math3d.Vec3 {
	l2 := v.LenSq()
	if l2 > 1e-10 && !isInf32(l2) {
		return v.Scale(1.0 / float32(math.Sqrt(float64(l2))))
	}
	return fallback
}

func animeMulVec3(a, b math3d.Vec3) math3d.Vec3 {
	return math3d.Vec3{X: a.X * b.X, Y: a.Y * b.Y, Z: a.Z * b.Z}
}

func animeMaxVec3Zero(v math3d.Vec3) math3d.Vec3 {
	var out math3d.Vec3
	if v.X > 0 && !isInf32(v.X) {
		out.X = v.X
	}
	if v.Y > 0 && !isInf32(v.Y) {
		out.Y = v.Y
	}
	if v.Z > 0 && !isInf32(v.Z) {
		out.Z = v.Z
	}
	return out
}

func animeHash21(p math3d.Vec2) float32 {
	p3x := animeFract(p.X * 0.1031)
	p3y := animeFract(p.Y * 0.1031)
	p3z := p3x
	d := p3x*(p3y+33.33) + p3y*(p3z+33.33) + p3z*(p3x+33.33)
	p3x += d
	p3y += d
	p3z += d
	return animeFract((p3x + p3y) * p3z)
}

func animeVNoise(p math3d.Vec2) float32 {
	ix := float32(math.Floor(float64(p.X)))
	iy := float32(math.Floor(float64(p.Y)))
	fx := p.X - ix
	fy := p.Y - iy
	ux := fx * fx * (3.0 - 2.0*fx)
	uy := fy * fy * (3.0 - 2.0*fy)
	a := animeHash21(math3d.Vec2{X: ix, Y: iy})
	b := animeHash21(math3d.Vec2{X: ix + 1, Y: iy})
	c := animeHash21(math3d.Vec2{X: ix, Y: iy + 1})
	d := animeHash21(math3d.Vec2{X: ix + 1, Y: iy + 1})
	return animeMix(animeMix(a, b, ux), animeMix(c, d, ux), uy)
}

func animeFBM3(p math3d.Vec2) float32 {
	v := float32(0)
	a := float32(0.52)
	for range 3 {
		v += animeVNoise(p) * a
		p = math3d.Vec2{X: p.X*2.07 + 13.7, Y: p.Y*2.07 + 7.9}
		a *= 0.5
	}
	return v
}
