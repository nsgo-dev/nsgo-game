package render3d

import (
	"errors"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// OutlinePass is an alias for [SelectionOutlinePass].
type OutlinePass = SelectionOutlinePass

// Screen-space selection outline constants and limits.
const (
	// MaxSelectionOutlineIDs is the maximum number of distinct object-ID colors
	// supported by [SelectionOutlinePass.ApplyWithObjectID] and [SelectionOutlinePass.PrepareWithObjectID].
	MaxSelectionOutlineIDs = 64

	// MinSelectionOutlineThickness is the minimum outline width in pixels.
	MinSelectionOutlineThickness float32 = 0.5
	// MaxSelectionOutlineThickness is the maximum outline width in pixels.
	MaxSelectionOutlineThickness float32 = 32.0
	// MaxSelectionOutlineGlow is the maximum soft outer halo intensity.
	MaxSelectionOutlineGlow float32 = 2.0

	defaultOutlineThickness float32 = 2.0
	defaultOutlineStrength  float32 = 1.0
	defaultOutlineDepthBias float32 = 1e-4

	outlineMaskSceneUniformSize = 32
	outlineMaskDrawUniformSize  = 80
	outlineSeedUniformSize      = 16
	outlineIDSeedUniformSize    = 16 + MaxSelectionOutlineIDs*16 // 1040 bytes
	outlineJFAStepUniformSize   = 32
	outlineCompositeUniformSize = 64

	outlineJFAStepSlotCount     = 7 // step sizes: 1, 2, 4, 8, 16, 32, 64
	outlineMaskSceneRingCap     = 32
	outlineMaskDrawInitialCap   = 256
	outlineSeedRingCap          = 32
	outlineIDSeedRingCap        = 16
	outlineCompositeRingCap     = 64
	outlineUnframedRetiredBGCap = 16
	outlineMaxGlowTotalReachPx  = 48.0
	outlineResourceOwner        = "selection_outline"
)

const outlineFullscreenVertexWGSL = `
struct OutlineFSOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_outline_fs(@builtin(vertex_index) vid: u32) -> OutlineFSOut {
	var out: OutlineFSOut;
	let x = select(-1.0, 3.0, vid == 1u);
	let y = select(-1.0, 3.0, vid == 2u);
	out.clip = vec4<f32>(x, y, 0.0, 1.0);
	out.uv = vec2<f32>(x * 0.5 + 0.5, 0.5 - y * 0.5);
	return out;
}
`

// Mask rendering shader prelude shared by static, instanced, and skinned variants.
// Bind groups:
//   - @group(0) @binding(0): CameraBuffer (CameraWGSL)
//   - @group(1) @binding(0..2): OutlineMaskSceneUniform (dynamic), scene_depth, nearest sampler
//   - @group(2) @binding(0..2): OutlineMaskDrawUniform (dynamic), alpha_tex, alpha_samp
//   - @group(3) @binding(0): GPUSkinPalette (skinned variant only)
const outlineMaskCommonWGSL = CameraWGSL + `
struct OutlineMaskScene {
	viewport: vec4<f32>, // x=1/w, y=1/h, z=depth_bias, w=reversed_z (0 or 1)
	flags: vec4<f32>,    // x=has_depth (0 or 1)
}

struct OutlineMaskDraw {
	model: mat4x4<f32>,
	alpha_params: vec4<f32>, // x=alpha_cutoff, y=alpha_factor, z=has_alpha_tex (0 or 1), w=0
}

@group(1) @binding(0) var<uniform> mask_scene: OutlineMaskScene;
@group(1) @binding(1) var mask_scene_depth: texture_depth_2d;
@group(1) @binding(2) var mask_depth_samp: sampler;

@group(2) @binding(0) var<uniform> mask_draw: OutlineMaskDraw;
@group(2) @binding(1) var mask_alpha_tex: texture_2d<f32>;
@group(2) @binding(2) var mask_alpha_samp: sampler;

struct OutlineMaskVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@fragment
fn fs_outline_mask(in: OutlineMaskVertexOut) -> @location(0) vec4<f32> {
	let cutoff = mask_draw.alpha_params.x;
	if (cutoff > 0.0) {
		var alpha = mask_draw.alpha_params.y;
		if (mask_draw.alpha_params.z > 0.5) {
			alpha = alpha * textureSampleLevel(mask_alpha_tex, mask_alpha_samp, in.uv, 0.0).a;
		}
		if (alpha < cutoff) {
			discard;
		}
	}

	var is_vis = true;
	if (mask_scene.flags.x > 0.5) {
		let uv = clamp(in.clip.xy * mask_scene.viewport.xy, vec2<f32>(0.0, 0.0), vec2<f32>(1.0, 1.0));
		let scene_d = textureSampleLevel(mask_scene_depth, mask_depth_samp, uv, 0);
		let frag_d = in.clip.z;
		let bias = mask_scene.viewport.z;
		let is_rev = mask_scene.viewport.w > 0.5;
		is_vis = select(frag_d <= scene_d + bias, frag_d >= scene_d - bias, is_rev);
	}

	// Rendered with additive (1 + 1) saturated blend into RGBA8Unorm:
	// R = selected, G = visible, B = occluded, A = selected.
	// If any selected fragment at a pixel is visible (e.g. front face), G saturates to 1
	// even if a back face also writes B = 1 at the same pixel.
	if (is_vis) {
		return vec4<f32>(1.0, 1.0, 0.0, 1.0);
	}
	return vec4<f32>(1.0, 0.0, 1.0, 1.0);
}
`

const outlineMaskStaticWGSL = outlineMaskCommonWGSL + `
struct OutlineMaskStaticIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

@vertex
fn vs_outline_mask(in: OutlineMaskStaticIn) -> OutlineMaskVertexOut {
	var out: OutlineMaskVertexOut;
	let world = mask_draw.model * vec4<f32>(in.pos, 1.0);
	out.clip = camera.view_proj * world;
	out.uv = in.uv;
	return out;
}
`

const outlineMaskInstancedWGSL = outlineMaskCommonWGSL + `
struct OutlineMaskInstIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) m0: vec4<f32>,
	@location(4) m1: vec4<f32>,
	@location(5) m2: vec4<f32>,
	@location(6) m3: vec4<f32>,
	@location(7) inst_color: vec4<f32>,
	@location(8) inst_custom: vec4<f32>,
}

@vertex
fn vs_outline_mask_inst(in: OutlineMaskInstIn) -> OutlineMaskVertexOut {
	var out: OutlineMaskVertexOut;
	let model = mat4x4<f32>(in.m0, in.m1, in.m2, in.m3);
	let world = model * vec4<f32>(in.pos, 1.0);
	out.clip = camera.view_proj * world;
	out.uv = in.uv;
	return out;
}
`

const outlineMaskSkinnedWGSL = outlineMaskCommonWGSL + "\n" + skinPaletteStructWGSL +
	"@group(3) @binding(0) var<uniform> skin: SkinPalette;\n" +
	skinFunctionsWGSL + skinnedVertexInWGSL + `
@vertex
fn vs_outline_mask_skinned(in: SkinnedVertexIn) -> OutlineMaskVertexOut {
	var out: OutlineMaskVertexOut;
	let skinned = skin_position(in.pos, in.joints, in.weights);
	let world = mask_draw.model * vec4<f32>(skinned, 1.0);
	out.clip = camera.view_proj * world;
	out.uv = in.uv;
	return out;
}
`

const outlineSeedWGSL = outlineFullscreenVertexWGSL + `
struct OutlineSeedParams {
	params: vec4<f32>, // x=depth_bias, y=reversed_z (0 or 1), z=compare_depth (0 or 1), w=0
}

@group(0) @binding(0) var<uniform> u: OutlineSeedParams;
@group(0) @binding(1) var mask_tex: texture_2d<f32>;
@group(0) @binding(2) var mask_depth_tex: texture_depth_2d;
@group(0) @binding(3) var scene_depth_tex: texture_depth_2d;
@group(0) @binding(4) var nearest_samp: sampler;

@fragment
fn fs_outline_seed(in: OutlineFSOut) -> @location(0) vec4<f32> {
	let m = textureSampleLevel(mask_tex, nearest_samp, in.uv, 0.0);
	if (m.r <= 0.5) {
		return vec4<f32>(0.0, 0.0, 0.0, 0.0);
	}
	var is_vis = true;
	if (u.params.z > 0.5) {
		let md = textureSampleLevel(mask_depth_tex, nearest_samp, in.uv, 0);
		let sd = textureSampleLevel(scene_depth_tex, nearest_samp, in.uv, 0);
		let bias = u.params.x;
		let is_rev = u.params.y > 0.5;
		is_vis = select(md <= sd + bias, md >= sd - bias, is_rev);
	} else {
		// Standard channel convention: R=selected, G=visible, B=occluded.
		// Binary single-channel masks (R=1, G=0, B=0) and white masks (1,1,1,1)
		// are treated as visible; occluded requires G <= 0.5 and B > 0.5.
		is_vis = (m.g > 0.5) || (m.b <= 0.5);
	}
	return vec4<f32>(0.0, 0.0, select(0.0, 1.0, is_vis), 1.0);
}
`

const outlineIDSeedWGSL = outlineFullscreenVertexWGSL + `
struct OutlineIDSeedParams {
	meta: vec4<f32>, // x=count, y=is_srgb (0 or 1)
	ids: array<vec4<f32>, 64>,
}

@group(0) @binding(0) var<uniform> u: OutlineIDSeedParams;
@group(0) @binding(1) var id_tex: texture_2d<f32>;
@group(0) @binding(2) var nearest_samp: sampler;

fn outline_lin_to_srgb_ch(c: f32) -> f32 {
	let v = clamp(c, 0.0, 1.0);
	if (v <= 0.0031308) {
		return v * 12.92;
	}
	return 1.055 * pow(v, 0.41666666) - 0.055;
}

@fragment
fn fs_outline_id_seed(in: OutlineFSOut) -> @location(0) vec4<f32> {
	let s = textureSampleLevel(id_tex, nearest_samp, in.uv, 0.0);
	var rgb = s.rgb;
	if (u.meta.y > 0.5) {
		rgb = vec3<f32>(
			outline_lin_to_srgb_ch(rgb.x),
			outline_lin_to_srgb_ch(rgb.y),
			outline_lin_to_srgb_ch(rgb.z),
		);
	}
	let count = i32(u.meta.x + 0.5);
	for (var i: i32 = 0; i < 64; i = i + 1) {
		if (i >= count) {
			break;
		}
		let diff = abs(rgb - u.ids[i].rgb);
		if (diff.x < 0.003 && diff.y < 0.003 && diff.z < 0.003) {
			return vec4<f32>(0.0, 0.0, 1.0, 1.0);
		}
	}
	return vec4<f32>(0.0, 0.0, 0.0, 0.0);
}
`

const outlineJFAWGSL = outlineFullscreenVertexWGSL + `
struct OutlineJFAStep {
	step_info: vec4<f32>, // x=step_px, y=step_px/width, z=step_px/height, w=0
	reserved: vec4<f32>,
}

@group(0) @binding(0) var<uniform> u: OutlineJFAStep;
@group(0) @binding(1) var jfa_src: texture_2d<f32>;
@group(0) @binding(2) var nearest_samp: sampler;

@fragment
fn fs_outline_jfa(in: OutlineFSOut) -> @location(0) vec4<f32> {
	let uv = in.uv;
	let center = textureSampleLevel(jfa_src, nearest_samp, uv, 0.0);
	if (center.a > 0.5 && dot(center.xy, center.xy) < 0.25) {
		return center;
	}

	var best = center;
	var best_d2: f32 = 1e20;
	if (best.a > 0.5) {
		best_d2 = dot(best.xy, best.xy);
	}

	let s = u.step_info.x;
	let du = u.step_info.y;
	let dv = u.step_info.z;

	let u_l = uv.x - du;
	let u_r = uv.x + du;
	let v_u = uv.y - dv;
	let v_d = uv.y + dv;

	// Cardinal neighbors: (-s, 0), (+s, 0), (0, -s), (0, +s)
	if (u_l > 0.0) {
		let n = textureSampleLevel(jfa_src, nearest_samp, vec2<f32>(u_l, uv.y), 0.0);
		if (n.a > 0.5) {
			let c = vec2<f32>(n.x - s, n.y);
			let d2 = dot(c, c);
			if (d2 + 0.001 < best_d2 || (abs(d2 - best_d2) <= 0.001 && n.z > best.z)) {
				best_d2 = d2;
				best = vec4<f32>(c, n.z, 1.0);
			}
		}
	}
	if (u_r < 1.0) {
		let n = textureSampleLevel(jfa_src, nearest_samp, vec2<f32>(u_r, uv.y), 0.0);
		if (n.a > 0.5) {
			let c = vec2<f32>(n.x + s, n.y);
			let d2 = dot(c, c);
			if (d2 + 0.001 < best_d2 || (abs(d2 - best_d2) <= 0.001 && n.z > best.z)) {
				best_d2 = d2;
				best = vec4<f32>(c, n.z, 1.0);
			}
		}
	}
	if (v_u > 0.0) {
		let n = textureSampleLevel(jfa_src, nearest_samp, vec2<f32>(uv.x, v_u), 0.0);
		if (n.a > 0.5) {
			let c = vec2<f32>(n.x, n.y - s);
			let d2 = dot(c, c);
			if (d2 + 0.001 < best_d2 || (abs(d2 - best_d2) <= 0.001 && n.z > best.z)) {
				best_d2 = d2;
				best = vec4<f32>(c, n.z, 1.0);
			}
		}
	}
	if (v_d < 1.0) {
		let n = textureSampleLevel(jfa_src, nearest_samp, vec2<f32>(uv.x, v_d), 0.0);
		if (n.a > 0.5) {
			let c = vec2<f32>(n.x, n.y + s);
			let d2 = dot(c, c);
			if (d2 + 0.001 < best_d2 || (abs(d2 - best_d2) <= 0.001 && n.z > best.z)) {
				best_d2 = d2;
				best = vec4<f32>(c, n.z, 1.0);
			}
		}
	}

	// Diagonal neighbors: (-s, -s), (+s, -s), (-s, +s), (+s, +s)
	if (u_l > 0.0 && v_u > 0.0) {
		let n = textureSampleLevel(jfa_src, nearest_samp, vec2<f32>(u_l, v_u), 0.0);
		if (n.a > 0.5) {
			let c = vec2<f32>(n.x - s, n.y - s);
			let d2 = dot(c, c);
			if (d2 + 0.001 < best_d2 || (abs(d2 - best_d2) <= 0.001 && n.z > best.z)) {
				best_d2 = d2;
				best = vec4<f32>(c, n.z, 1.0);
			}
		}
	}
	if (u_r < 1.0 && v_u > 0.0) {
		let n = textureSampleLevel(jfa_src, nearest_samp, vec2<f32>(u_r, v_u), 0.0);
		if (n.a > 0.5) {
			let c = vec2<f32>(n.x + s, n.y - s);
			let d2 = dot(c, c);
			if (d2 + 0.001 < best_d2 || (abs(d2 - best_d2) <= 0.001 && n.z > best.z)) {
				best_d2 = d2;
				best = vec4<f32>(c, n.z, 1.0);
			}
		}
	}
	if (u_l > 0.0 && v_d < 1.0) {
		let n = textureSampleLevel(jfa_src, nearest_samp, vec2<f32>(u_l, v_d), 0.0);
		if (n.a > 0.5) {
			let c = vec2<f32>(n.x - s, n.y + s);
			let d2 = dot(c, c);
			if (d2 + 0.001 < best_d2 || (abs(d2 - best_d2) <= 0.001 && n.z > best.z)) {
				best_d2 = d2;
				best = vec4<f32>(c, n.z, 1.0);
			}
		}
	}
	if (u_r < 1.0 && v_d < 1.0) {
		let n = textureSampleLevel(jfa_src, nearest_samp, vec2<f32>(u_r, v_d), 0.0);
		if (n.a > 0.5) {
			let c = vec2<f32>(n.x + s, n.y + s);
			let d2 = dot(c, c);
			if (d2 + 0.001 < best_d2 || (abs(d2 - best_d2) <= 0.001 && n.z > best.z)) {
				best_d2 = d2;
				best = vec4<f32>(c, n.z, 1.0);
			}
		}
	}
	return best;
}
`

const outlineCompositeWGSL = outlineFullscreenVertexWGSL + `
struct OutlineCompositeParams {
	visible_color: vec4<f32>,
	hidden_color: vec4<f32>,
	params: vec4<f32>, // x=thickness, y=strength, z=glow, w=glow_radius
	pulse: vec4<f32>,  // x=pulse_scale
}

@group(0) @binding(0) var<uniform> u: OutlineCompositeParams;
@group(0) @binding(1) var scene_tex: texture_2d<f32>;
@group(0) @binding(2) var jfa_tex: texture_2d<f32>;
@group(0) @binding(3) var nearest_samp: sampler;

fn eval_outline_color(uv: vec2<f32>) -> vec4<f32> {
	let jfa = textureSampleLevel(jfa_tex, nearest_samp, uv, 0.0);
	if (jfa.a < 0.5) {
		return vec4<f32>(0.0, 0.0, 0.0, 0.0);
	}
	let d = length(jfa.xy);
	// Interior pixels of the selected silhouette have exact offset (0, 0) -> never fill interior.
	if (d < 0.5) {
		return vec4<f32>(0.0, 0.0, 0.0, 0.0);
	}

	let thickness = u.params.x;
	let strength = u.params.y;
	let glow = u.params.z;
	let glow_radius = u.params.w;

	let edge_alpha = 1.0 - smoothstep(thickness, thickness + 1.0, d);
	var glow_alpha: f32 = 0.0;
	if (glow > 0.0001 && glow_radius > 0.0001) {
		let t = clamp((d - thickness) / glow_radius, 0.0, 1.0);
		let falloff = (1.0 - t) * (1.0 - t);
		glow_alpha = falloff * clamp(glow * 0.55, 0.0, 1.0);
	}

	let coverage = max(edge_alpha, glow_alpha);
	if (coverage <= 0.0001) {
		return vec4<f32>(0.0, 0.0, 0.0, 0.0);
	}

	let edge_col = select(u.hidden_color, u.visible_color, jfa.z > 0.5);
	let alpha = clamp(coverage * edge_col.a * strength * u.pulse.x, 0.0, 1.0);
	return vec4<f32>(edge_col.rgb, alpha);
}

@fragment
fn fs_outline_composite(in: OutlineFSOut) -> @location(0) vec4<f32> {
	let scene = textureSampleLevel(scene_tex, nearest_samp, in.uv, 0.0);
	let ol = eval_outline_color(in.uv);
	if (ol.a <= 0.0001) {
		return scene;
	}
	let out_rgb = mix(scene.rgb, ol.rgb, ol.a);
	let out_a = ol.a + scene.a * (1.0 - ol.a);
	return vec4<f32>(out_rgb, out_a);
}
`

const outlineOverlayWGSL = outlineFullscreenVertexWGSL + `
struct OutlineCompositeParams {
	visible_color: vec4<f32>,
	hidden_color: vec4<f32>,
	params: vec4<f32>, // x=thickness, y=strength, z=glow, w=glow_radius
	pulse: vec4<f32>,  // x=pulse_scale
}

@group(0) @binding(0) var<uniform> u: OutlineCompositeParams;
@group(0) @binding(1) var jfa_tex: texture_2d<f32>;
@group(0) @binding(2) var nearest_samp: sampler;

@fragment
fn fs_outline_overlay(in: OutlineFSOut) -> @location(0) vec4<f32> {
	let jfa = textureSampleLevel(jfa_tex, nearest_samp, in.uv, 0.0);
	if (jfa.a < 0.5) {
		discard;
	}
	let d = length(jfa.xy);
	if (d < 0.5) {
		discard;
	}

	let thickness = u.params.x;
	let strength = u.params.y;
	let glow = u.params.z;
	let glow_radius = u.params.w;

	let edge_alpha = 1.0 - smoothstep(thickness, thickness + 1.0, d);
	var glow_alpha: f32 = 0.0;
	if (glow > 0.0001 && glow_radius > 0.0001) {
		let t = clamp((d - thickness) / glow_radius, 0.0, 1.0);
		let falloff = (1.0 - t) * (1.0 - t);
		glow_alpha = falloff * clamp(glow * 0.55, 0.0, 1.0);
	}

	let coverage = max(edge_alpha, glow_alpha);
	let edge_col = select(u.hidden_color, u.visible_color, jfa.z > 0.5);
	let alpha = clamp(coverage * edge_col.a * strength * u.pulse.x, 0.0, 1.0);
	if (alpha <= 0.0001) {
		discard;
	}
	return vec4<f32>(edge_col.rgb, alpha);
}
`

const outlineBlitWGSL = outlineFullscreenVertexWGSL + `
@group(0) @binding(0) var src_tex: texture_2d<f32>;
@group(0) @binding(1) var nearest_samp: sampler;

@fragment
fn fs_outline_blit(in: OutlineFSOut) -> @location(0) vec4<f32> {
	return textureSampleLevel(src_tex, nearest_samp, in.uv, 0.0);
}
`

// SelectionOutlineOptions configures [NewSelectionOutlinePass] and optional per-draw
// style overrides for [SelectionOutlinePass.Apply], [SelectionOutlinePass.ApplyWithMask],
// [SelectionOutlinePass.ApplyWithMaskDepth], [SelectionOutlinePass.ApplyWithObjectID],
// [SelectionOutlinePass.Prepare], and [SelectionOutlinePass.Composite].
type SelectionOutlineOptions struct {
	// Label names GPU resources and passes in capture tools (defaults to "render3d.selection_outline").
	Label string
	// Width and Height specify the viewport dimensions in pixels (required for NewSelectionOutlinePass).
	Width  uint32
	Height uint32
	// ColorFormat sets the scene color and Composite target format. Zero defaults to dev.SurfaceFormat() (or FormatRGBA8Unorm).
	ColorFormat gpu.TextureFormat
	// OutputFormat sets an alternate destination format for Apply (e.g. swapchain format when ColorFormat is RGBA16Float). Zero defaults to dev.SurfaceFormat() (or ColorFormat).
	OutputFormat gpu.TextureFormat
	// SampleCount sets the MSAA sample count used by Composite (0 or 1 = single-sampled; 2 or 4 = MSAA).
	SampleCount uint32
	// ReversedZ selects reversed-Z [1, 0] depth comparison instead of standard-Z [0, 1].
	ReversedZ bool
	// Retained opts GPU resources into automatic recreation after device loss.
	Retained bool

	// VisibleEdgeColor is the RGBA color of unoccluded silhouette edges.
	VisibleEdgeColor [4]float32
	// HiddenEdgeColor is the RGBA color of depth-occluded (X-ray) silhouette edges.
	// Setting HiddenEdgeColor[3] == 0 suppresses occluded outlines. Note that because
	// visible and occluded seeds share one Euclidean Jump Flood distance field, an
	// occluded selected object immediately adjacent to a visible selected object
	// (within EdgeThickness pixels) owns exterior pixels closer to the occluded seed
	// and suppresses them when HiddenEdgeColor[3] == 0.
	HiddenEdgeColor [4]float32
	// EdgeThickness sets the silhouette outline width in pixels. Zero defaults to 2.0; positive values are clamped to [0.5, 32].
	EdgeThickness float32
	// EdgeStrength scales outline opacity/intensity. Zero defaults to 1.0 (set color alpha to 0 to suppress an edge).
	EdgeStrength float32
	// EdgeGlow sets soft outer radial halo intensity beyond the crisp edge in [0, 2]. Zero disables outer glow.
	EdgeGlow float32
	// DepthBias is the NDC depth tolerance used when classifying visible vs occluded fragments against scene depth. Zero defaults to 1e-4.
	DepthBias float32
	// PulsePeriod optionally sets a sinusoidal pulse period in seconds (0 = steady, no pulse).
	PulsePeriod float32
	// PulseTime sets the animation clock in seconds when PulsePeriod > 0.
	PulseTime float32
}

// DefaultSelectionOutlineOptions returns balanced defaults for [SelectionOutlinePass]:
// bright amber visible edges, dimmed blue X-ray occluded edges, 2px thickness, and no glow.
func DefaultSelectionOutlineOptions() SelectionOutlineOptions {
	return SelectionOutlineOptions{
		VisibleEdgeColor: [4]float32{1.0, 0.72, 0.12, 1.0},
		HiddenEdgeColor:  [4]float32{0.22, 0.62, 1.0, 0.45},
		EdgeThickness:    defaultOutlineThickness,
		EdgeStrength:     defaultOutlineStrength,
		EdgeGlow:         0.0,
		DepthBias:        defaultOutlineDepthBias,
	}
}

// Validate checks that every field of o is finite and within its valid range.
// Every error wraps [ErrInvalidPostProcess].
func (o SelectionOutlineOptions) Validate() error {
	if err := postValidateSize(o.Width, o.Height); err != nil {
		return err
	}
	if o.ColorFormat != gpu.FormatUndefined && (o.ColorFormat.IsDepthStencil() || o.ColorFormat.IsCompressed()) {
		return fmt.Errorf("%w: unsupported selection outline ColorFormat %s", ErrInvalidPostProcess, o.ColorFormat)
	}
	if o.OutputFormat != gpu.FormatUndefined && (o.OutputFormat.IsDepthStencil() || o.OutputFormat.IsCompressed()) {
		return fmt.Errorf("%w: unsupported selection outline OutputFormat %s", ErrInvalidPostProcess, o.OutputFormat)
	}
	if o.SampleCount != 0 && o.SampleCount != 1 && o.SampleCount != 2 && o.SampleCount != 4 {
		return fmt.Errorf("%w: selection outline SampleCount %d must be 0, 1, 2, or 4", ErrInvalidPostProcess, o.SampleCount)
	}
	return o.validateStyle()
}

func (o SelectionOutlineOptions) validateStyle() error {
	for i, c := range o.VisibleEdgeColor {
		if !finite(c) || c < 0 {
			return fmt.Errorf("%w: VisibleEdgeColor[%d] %v must be finite and >= 0", ErrInvalidPostProcess, i, c)
		}
	}
	if o.VisibleEdgeColor[3] > 1 {
		return fmt.Errorf("%w: VisibleEdgeColor[3] alpha %v must be in [0, 1]", ErrInvalidPostProcess, o.VisibleEdgeColor[3])
	}
	for i, c := range o.HiddenEdgeColor {
		if !finite(c) || c < 0 {
			return fmt.Errorf("%w: HiddenEdgeColor[%d] %v must be finite and >= 0", ErrInvalidPostProcess, i, c)
		}
	}
	if o.HiddenEdgeColor[3] > 1 {
		return fmt.Errorf("%w: HiddenEdgeColor[3] alpha %v must be in [0, 1]", ErrInvalidPostProcess, o.HiddenEdgeColor[3])
	}
	if !finite(o.EdgeThickness) || o.EdgeThickness < 0 {
		return fmt.Errorf("%w: EdgeThickness %v must be finite and >= 0", ErrInvalidPostProcess, o.EdgeThickness)
	}
	if !finite(o.EdgeStrength) || o.EdgeStrength < 0 {
		return fmt.Errorf("%w: EdgeStrength %v must be finite and >= 0", ErrInvalidPostProcess, o.EdgeStrength)
	}
	if !finite(o.EdgeGlow) || o.EdgeGlow < 0 || o.EdgeGlow > MaxSelectionOutlineGlow {
		return fmt.Errorf("%w: EdgeGlow %v must be finite and in [0, %v]", ErrInvalidPostProcess, o.EdgeGlow, MaxSelectionOutlineGlow)
	}
	if !finite(o.DepthBias) || o.DepthBias < 0 {
		return fmt.Errorf("%w: DepthBias %v must be finite and >= 0", ErrInvalidPostProcess, o.DepthBias)
	}
	if !finite(o.PulsePeriod) || o.PulsePeriod < 0 {
		return fmt.Errorf("%w: PulsePeriod %v must be finite and >= 0", ErrInvalidPostProcess, o.PulsePeriod)
	}
	if !finite(o.PulseTime) {
		return fmt.Errorf("%w: PulseTime %v must be finite", ErrInvalidPostProcess, o.PulseTime)
	}
	return nil
}

// normalizeStyle fills unset scalar defaults and, when defaultZeroColors is true
// (used by NewSelectionOutlinePass when all style fields are left zero), fills
// default visible/hidden edge colors. Explicit all-zero edge colors passed to
// SetOptions or per-call overrides are preserved verbatim so callers can mute
// both edges cleanly.
func (o SelectionOutlineOptions) normalizeStyle(defaultZeroColors bool) SelectionOutlineOptions {
	defs := DefaultSelectionOutlineOptions()
	if defaultZeroColors && o.VisibleEdgeColor == ([4]float32{}) && o.HiddenEdgeColor == ([4]float32{}) &&
		o.EdgeThickness == 0 && o.EdgeStrength == 0 && o.EdgeGlow == 0 {
		o.VisibleEdgeColor = defs.VisibleEdgeColor
		o.HiddenEdgeColor = defs.HiddenEdgeColor
	}
	if o.EdgeThickness == 0 {
		o.EdgeThickness = defaultOutlineThickness
	} else {
		o.EdgeThickness = min(max(o.EdgeThickness, MinSelectionOutlineThickness), MaxSelectionOutlineThickness)
	}
	if o.EdgeStrength == 0 {
		o.EdgeStrength = defaultOutlineStrength
	}
	if o.DepthBias == 0 {
		o.DepthBias = defaultOutlineDepthBias
	}
	return o
}

func (o SelectionOutlineOptions) effectiveGlowRadius() float32 {
	if o.EdgeGlow <= 0 {
		return 0
	}
	base := max(o.EdgeThickness*2.0, 4.0)
	r := base * (0.5 + 0.5*o.EdgeGlow)
	maxGlow := max(outlineMaxGlowTotalReachPx-o.EdgeThickness, 0)
	return min(r, maxGlow)
}

func (o SelectionOutlineOptions) pulseScale() float32 {
	if o.PulsePeriod <= 0 {
		return 1.0
	}
	phase := 2.0 * math.Pi * float64(o.PulseTime) / float64(o.PulsePeriod)
	return float32(0.65 + 0.35*math.Cos(phase))
}

func (o SelectionOutlineOptions) hasVisibleOutput() bool {
	return o.VisibleEdgeColor[3] > 0 || o.HiddenEdgeColor[3] > 0
}

// SelectionOutlineMaskItem describes one selected mesh draw rendered into a
// [SelectionOutlinePass] silhouette mask via [SelectionOutlinePass.RenderMask]
// or [SelectionOutlineMaskPass.DrawItem].
type SelectionOutlineMaskItem struct {
	// Mesh draws a static [*GPUMesh] using [MeshVertexLayout] (leave nil when using SkinnedMesh).
	Mesh *GPUMesh
	// SkinnedMesh draws a GPU-skinned [*GPUSkinnedMesh] with SkinPalette (leave nil when using Mesh).
	SkinnedMesh *GPUSkinnedMesh
	// SkinPalette supplies joint matrices for SkinnedMesh.
	SkinPalette *GPUSkinPalette
	// Model transforms object space into world space. The zero matrix is treated as identity.
	Model math3d.Mat4
	// Instances optionally draws Mesh instanced via [*InstanceBuffer] (InstanceFirst..InstanceFirst+InstanceCount).
	// When Instances is non-nil, Model is ignored because each instance supplies its own transform.
	// Combining SkinnedMesh with Instances is not supported and returns ErrInvalidPostProcess.
	Instances     *InstanceBuffer
	InstanceFirst uint32
	InstanceCount uint32
	// AlphaTexture optionally supplies a base-color texture whose alpha channel is tested against AlphaCutoff.
	AlphaTexture *GPUTexture
	// AlphaSampler optionally samples AlphaTexture (nil uses the pass's linear-repeat sampler).
	AlphaSampler *GPUSampler
	// AlphaCutoff discards fragments whose effective alpha is below AlphaCutoff when > 0 (negative values are rejected).
	AlphaCutoff float32
	// AlphaFactor scales sampled alpha before comparing against AlphaCutoff (negative values are rejected; 0 defaults to 1.0).
	AlphaFactor float32
}

type outlineCachedBG struct {
	bg    *gpu.BindGroup
	owner *core.Scope
}

func (c *outlineCachedBG) close() error {
	var err error
	if c.bg != nil {
		err = c.bg.Close()
		c.bg = nil
	}
	if c.owner != nil {
		disposeScope(c.owner)
		c.owner = nil
	}
	return err
}

type outlineRetiredBuf struct {
	buf   *gpu.Buffer
	scope *core.Scope
	bytes uint64
}

type outlineAlphaBGKey struct {
	tex  *gpu.Texture
	samp *gpu.Sampler
}

// SelectionOutlinePass renders screen-space selective object silhouettes with distinct
// visible and depth-occluded (X-ray) edge styles, multi-pixel Euclidean Jump Flood
// distance dilation, and optional soft radial outer glow.
//
// It supports both:
//   - Built-in mask rendering ([SelectionOutlinePass.RenderMask] or [SelectionOutlinePass.BeginMaskPass] + [SelectionOutlineMaskPass.DrawItem]) for static, open/non-watertight, alpha-masked, skinned, and instanced meshes.
//   - Direct consumption of external masks ([SelectionOutlinePass.ApplyWithMask], [SelectionOutlinePass.ApplyWithMaskDepth]) or 24-bit RGB object-ID buffers ([SelectionOutlinePass.ApplyWithObjectID]).
//
// Once initialized for a given viewport size, steady-state frames perform zero GPU
// pipeline or render-target allocations. Call [SelectionOutlinePass.BeginFrame] once
// per frame when issuing multiple mask/apply passes in a single command encoder,
// [SelectionOutlinePass.Resize] when the viewport changes, and [SelectionOutlinePass.Close]
// to release GPU resources early (or dispose the owning [*core.Scope]).
type SelectionOutlinePass struct {
	cx            *core.Scope
	baseScope     *core.Scope
	targetScope   *core.Scope
	maskDrawScope *core.Scope
	dev           *gpu.Device
	devEpoch      uint32
	label         string
	width         uint32
	height        uint32
	colorFormat   gpu.TextureFormat
	outputFormat  gpu.TextureFormat
	sampleCount   uint32
	retained      bool
	opts          SelectionOutlineOptions

	nearestSamp *gpu.Sampler
	linearSamp  *gpu.Sampler

	fallbackWhiteTex *gpu.Texture
	fallbackDepthTex *gpu.Texture

	// Canonical camera and skin bind group layouts matching CameraBuffer and GPUSkinPalette,
	// allowing one compiled set of mask pipelines to serve arbitrary CameraBuffer and
	// GPUSkinPalette instances in the same pass or encoder without pipeline churn.
	maskCamLayout   *gpu.BindGroupLayout
	maskSkinLayout  *gpu.BindGroupLayout
	maskSceneLayout *gpu.BindGroupLayout
	maskDrawLayout  *gpu.BindGroupLayout
	seedLayout      *gpu.BindGroupLayout
	idSeedLayout    *gpu.BindGroupLayout
	jfaLayout       *gpu.BindGroupLayout
	compositeLayout *gpu.BindGroupLayout
	overlayLayout   *gpu.BindGroupLayout
	blitLayout      *gpu.BindGroupLayout

	maskStaticPipe     *gpu.Pipeline
	maskInstancedPipe  *gpu.Pipeline
	maskSkinnedPipe    *gpu.Pipeline
	seedPipe           *gpu.Pipeline
	idSeedPipe         *gpu.Pipeline
	jfaPipe            *gpu.Pipeline
	compositeColorPipe *gpu.Pipeline
	compositeOutPipe   *gpu.Pipeline // nil when outputFormat == colorFormat
	overlayColorPipe   *gpu.Pipeline
	overlayOutPipe     *gpu.Pipeline // nil when outputFormat == colorFormat
	blitColorPipe      *gpu.Pipeline
	blitOutPipe        *gpu.Pipeline // nil when outputFormat == colorFormat

	// Dynamic-offset uniform ring buffers (same-encoder multi-draw safe).
	align             uint64
	maskSceneBuf      *gpu.Buffer
	maskSceneNext     int
	maskDrawBuf       *gpu.Buffer
	maskDrawCap       int
	maskDrawNext      int
	maskDrawStride    uint64
	seedBuf           *gpu.Buffer
	seedNext          int
	idSeedBuf         *gpu.Buffer
	idSeedNext        int
	idSeedStride      uint64
	compositeBuf      *gpu.Buffer
	compositeNext     int
	maskDrawDefaultBG outlineCachedBG
	alphaDrawBGs      map[outlineAlphaBGKey]outlineCachedBG

	retiredMaskBufs []outlineRetiredBuf
	retiredBGs      []outlineCachedBG
	retiredBytes    uint64
	retiredTrackID  uint64
	maskDrawTrack   uint64

	// Size-dependent targets and static JFA bind groups (owned by targetScope).
	maskRT       *gpu.RenderTarget
	jfaRT        [2]*gpu.RenderTarget
	jfaStepBuf   *gpu.Buffer
	jfaStepBG    [2]*gpu.BindGroup
	overlayBG    [2]*gpu.BindGroup
	maskEmpty    bool
	maskCleared  bool
	preparedJFA  int
	preparedOK   bool
	frameStarted bool

	// Cached bind groups for external textures (each isolated in its own child scope;
	// replaced entries are retired rather than closed mid-encoder).
	cachedMaskSceneDepth *gpu.Texture
	cachedMaskSceneBG    outlineCachedBG

	cachedSeedMask       *gpu.Texture
	cachedSeedMaskDepth  *gpu.Texture
	cachedSeedSceneDepth *gpu.Texture
	cachedSeedBG         outlineCachedBG

	cachedIDSeedTex *gpu.Texture
	cachedIDSeedBG  outlineCachedBG

	cachedCompScene [2]*gpu.Texture
	cachedCompBG    [2]outlineCachedBG

	cachedBlitScene *gpu.Texture
	cachedBlitBG    outlineCachedBG

	att              [1]gpu.ColorAttachment
	maskSceneScratch [outlineMaskSceneUniformSize]byte
	maskDrawScratch  [outlineMaskDrawUniformSize]byte
	seedScratch      [outlineSeedUniformSize]byte
	idSeedScratch    [outlineIDSeedUniformSize]byte
	compositeScratch [outlineCompositeUniformSize]byte
	trackedBuffers   trackedResourceSet
	trackedTargets   trackedResourceSet
	closed           bool
}

func isNilOutlineRecorder(rec RenderPassRecorder) bool {
	if rec == nil {
		return true
	}
	switch v := rec.(type) {
	case *gpu.Encoder:
		return v == nil
	case *gpu.Frame:
		return v == nil
	default:
		return false
	}
}

func outlineAlignUp(size, align uint64) uint64 {
	if align <= 1 {
		return size
	}
	return ((size + align - 1) / align) * align
}

// NewSelectionOutlinePass creates a scope-owned screen-space [SelectionOutlinePass] on dev.
func NewSelectionOutlinePass(cx *core.Scope, dev *gpu.Device, opts SelectionOutlineOptions) (*SelectionOutlinePass, error) {
	if err := opts.Validate(); err != nil {
		return nil, err
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidPostProcess)
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}

	colorFmt := opts.ColorFormat
	if colorFmt == gpu.FormatUndefined {
		colorFmt = dev.SurfaceFormat()
		if colorFmt == gpu.FormatUndefined {
			colorFmt = gpu.FormatRGBA8Unorm
		}
	}
	outFmt := opts.OutputFormat
	if outFmt == gpu.FormatUndefined {
		if dev.SurfaceFormat() != gpu.FormatUndefined {
			outFmt = dev.SurfaceFormat()
		} else {
			outFmt = colorFmt
		}
	}
	samples := opts.SampleCount
	if samples == 0 {
		samples = 1
	}
	label := opts.Label
	if label == "" {
		label = "render3d.selection_outline"
	}

	normOpts := opts.normalizeStyle(true)
	normOpts.Label = label
	normOpts.ColorFormat = colorFmt
	normOpts.OutputFormat = outFmt
	normOpts.SampleCount = samples

	align := uint64(dev.Limits().MinUniformBufferAlignment)
	if align < 256 {
		align = 256
	}

	baseScope := childScope(cx)
	p := &SelectionOutlinePass{
		cx:             cx,
		baseScope:      baseScope,
		dev:            dev,
		devEpoch:       dev.Epoch(),
		label:          label,
		width:          opts.Width,
		height:         opts.Height,
		colorFormat:    colorFmt,
		outputFormat:   outFmt,
		sampleCount:    samples,
		retained:       opts.Retained,
		opts:           normOpts,
		align:          align,
		maskDrawStride: outlineAlignUp(outlineMaskDrawUniformSize, align),
		idSeedStride:   outlineAlignUp(outlineIDSeedUniformSize, align),
		maskDrawCap:    outlineMaskDrawInitialCap,
		alphaDrawBGs:   make(map[outlineAlphaBGKey]outlineCachedBG, 8),
		maskEmpty:      true,
	}

	if err := p.initBaseResources(dev); err != nil {
		_ = p.Close()
		return nil, err
	}
	if err := p.allocTargets(dev); err != nil {
		_ = p.Close()
		return nil, err
	}
	if cx != nil {
		cx.Cleanup(func() {
			_ = p.Close()
		})
	}
	return p, nil
}

func (p *SelectionOutlinePass) initBaseResources(dev *gpu.Device) error {
	var err error
	p.nearestSamp, err = dev.CreateSampler(p.baseScope, gpu.SamplerDesc{
		Label:        p.label + ".nearest",
		MinFilter:    gpu.FilterNearest,
		MagFilter:    gpu.FilterNearest,
		MipmapFilter: gpu.FilterNearest,
		AddressU:     gpu.AddressClampToEdge,
		AddressV:     gpu.AddressClampToEdge,
		AddressW:     gpu.AddressClampToEdge,
		Retained:     p.retained,
	})
	if err != nil {
		return err
	}
	p.linearSamp, err = dev.CreateSampler(p.baseScope, gpu.SamplerDesc{
		Label:        p.label + ".linear",
		MinFilter:    gpu.FilterLinear,
		MagFilter:    gpu.FilterLinear,
		MipmapFilter: gpu.FilterNearest,
		AddressU:     gpu.AddressRepeat,
		AddressV:     gpu.AddressRepeat,
		AddressW:     gpu.AddressRepeat,
		Retained:     p.retained,
	})
	if err != nil {
		return err
	}

	// 1x1 white fallback texture for opaque items without an alpha map.
	p.fallbackWhiteTex, err = dev.CreateTexture(p.baseScope, gpu.TextureDesc{
		Label:     p.label + ".fallback.white",
		Width:     1,
		Height:    1,
		MipLevels: 1,
		Format:    gpu.FormatRGBA8Unorm,
		Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
		Retained:  p.retained,
	})
	if err != nil {
		return err
	}
	white := [4]byte{255, 255, 255, 255}
	dev.WriteTextureMip(p.fallbackWhiteTex, 0, 0, white[:], 4)
	p.trackedBuffers.add(nil, GPUResource{
		Label:  p.label + ".fallback.white",
		Kind:   GPUResourceTexture,
		Bytes:  4,
		Format: gpu.FormatRGBA8Unorm.String(),
		Owner:  outlineResourceOwner,
	})

	// 1x1 depth fallback texture so texture_depth_2d bindings are always valid even when sceneDepth == nil.
	p.fallbackDepthTex, err = dev.CreateTexture(p.baseScope, gpu.TextureDesc{
		Label:     p.label + ".fallback.depth",
		Width:     1,
		Height:    1,
		MipLevels: 1,
		Format:    gpu.FormatDepth32Float,
		Usage:     gpu.TextureRenderAttachment | gpu.TextureSampled,
		Retained:  p.retained,
	})
	if err != nil {
		return err
	}
	p.trackedBuffers.add(nil, GPUResource{
		Label:  p.label + ".fallback.depth",
		Kind:   GPUResourceTexture,
		Bytes:  4,
		Format: gpu.FormatDepth32Float.String(),
		Owner:  outlineResourceOwner,
	})

	// Dynamic-offset uniform ring buffers.
	maskSceneBytes := uint64(outlineMaskSceneRingCap) * p.align
	p.maskSceneBuf, err = dev.CreateBuffer(p.baseScope, gpu.BufferDesc{
		Label:    p.label + ".mask_scene.u",
		Size:     maskSceneBytes,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Retained: p.retained,
	})
	if err != nil {
		return err
	}
	p.trackedBuffers.add(nil, GPUResource{
		Label: p.label + ".mask_scene.u",
		Kind:  GPUResourceBuffer,
		Bytes: maskSceneBytes,
		Owner: outlineResourceOwner,
	})

	// Isolate maskDrawBuf in its own replaceable child scope so dynamic growth never leaks cleanups.
	p.maskDrawScope = childScope(p.cx)
	maskDrawBytes := uint64(p.maskDrawCap) * p.maskDrawStride
	p.maskDrawBuf, err = dev.CreateBuffer(p.maskDrawScope, gpu.BufferDesc{
		Label:    p.label + ".mask_draw.u",
		Size:     maskDrawBytes,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Retained: p.retained,
	})
	if err != nil {
		return err
	}
	p.maskDrawTrack = trackGPUResource(nil, GPUResource{
		Label: p.label + ".mask_draw.u",
		Kind:  GPUResourceBuffer,
		Bytes: maskDrawBytes,
		Owner: outlineResourceOwner,
	})

	seedBytes := uint64(outlineSeedRingCap) * p.align
	p.seedBuf, err = dev.CreateBuffer(p.baseScope, gpu.BufferDesc{
		Label:    p.label + ".seed.u",
		Size:     seedBytes,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Retained: p.retained,
	})
	if err != nil {
		return err
	}
	p.trackedBuffers.add(nil, GPUResource{
		Label: p.label + ".seed.u",
		Kind:  GPUResourceBuffer,
		Bytes: seedBytes,
		Owner: outlineResourceOwner,
	})

	idSeedBytes := uint64(outlineIDSeedRingCap) * p.idSeedStride
	p.idSeedBuf, err = dev.CreateBuffer(p.baseScope, gpu.BufferDesc{
		Label:    p.label + ".id_seed.u",
		Size:     idSeedBytes,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Retained: p.retained,
	})
	if err != nil {
		return err
	}
	p.trackedBuffers.add(nil, GPUResource{
		Label: p.label + ".id_seed.u",
		Kind:  GPUResourceBuffer,
		Bytes: idSeedBytes,
		Owner: outlineResourceOwner,
	})

	compBytes := uint64(outlineCompositeRingCap) * p.align
	p.compositeBuf, err = dev.CreateBuffer(p.baseScope, gpu.BufferDesc{
		Label:    p.label + ".composite.u",
		Size:     compBytes,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Retained: p.retained,
	})
	if err != nil {
		return err
	}
	p.trackedBuffers.add(nil, GPUResource{
		Label: p.label + ".composite.u",
		Kind:  GPUResourceBuffer,
		Bytes: compBytes,
		Owner: outlineResourceOwner,
	})

	// Bind group layouts (including canonical CameraBuffer and GPUSkinPalette layouts).
	p.maskCamLayout, err = dev.CreateBindGroupLayoutDesc(p.baseScope, gpu.BindGroupLayoutDesc{
		Label: p.label + ".mask_cam.layout",
		Entries: []gpu.BindGroupLayoutEntry{{
			Binding:    0,
			Visibility: gpu.StageVertex | gpu.StageFragment,
			Type:       gpu.BindingUniform,
		}},
		Retained: p.retained,
	})
	if err != nil {
		return err
	}
	p.maskSkinLayout, err = dev.CreateBindGroupLayoutDesc(p.baseScope, gpu.BindGroupLayoutDesc{
		Label: p.label + ".mask_skin.layout",
		Entries: []gpu.BindGroupLayoutEntry{{
			Binding:    0,
			Visibility: gpu.StageVertex,
			Type:       gpu.BindingUniform,
		}},
		Retained: p.retained,
	})
	if err != nil {
		return err
	}
	p.maskSceneLayout, err = dev.CreateBindGroupLayoutDesc(p.baseScope, gpu.BindGroupLayoutDesc{
		Label: p.label + ".mask_scene.layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
		Retained: p.retained,
	})
	if err != nil {
		return err
	}
	p.maskDrawLayout, err = dev.CreateBindGroupLayoutDesc(p.baseScope, gpu.BindGroupLayoutDesc{
		Label: p.label + ".mask_draw.layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
		Retained: p.retained,
	})
	if err != nil {
		return err
	}
	p.seedLayout, err = dev.CreateBindGroupLayoutDesc(p.baseScope, gpu.BindGroupLayoutDesc{
		Label: p.label + ".seed.layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
		Retained: p.retained,
	})
	if err != nil {
		return err
	}
	p.idSeedLayout, err = dev.CreateBindGroupLayoutDesc(p.baseScope, gpu.BindGroupLayoutDesc{
		Label: p.label + ".id_seed.layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
		Retained: p.retained,
	})
	if err != nil {
		return err
	}
	p.jfaLayout, err = dev.CreateBindGroupLayoutDesc(p.baseScope, gpu.BindGroupLayoutDesc{
		Label: p.label + ".jfa.layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
		Retained: p.retained,
	})
	if err != nil {
		return err
	}
	p.compositeLayout, err = dev.CreateBindGroupLayoutDesc(p.baseScope, gpu.BindGroupLayoutDesc{
		Label: p.label + ".composite.layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
		Retained: p.retained,
	})
	if err != nil {
		return err
	}
	p.overlayLayout, err = dev.CreateBindGroupLayoutDesc(p.baseScope, gpu.BindGroupLayoutDesc{
		Label: p.label + ".overlay.layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
		Retained: p.retained,
	})
	if err != nil {
		return err
	}
	p.blitLayout, err = dev.CreateBindGroupLayoutDesc(p.baseScope, gpu.BindGroupLayoutDesc{
		Label: p.label + ".blit.layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
		Retained: p.retained,
	})
	if err != nil {
		return err
	}

	// Default draw bind group for opaque mask items (owned in its own child scope).
	defaultBG, err := p.createDefaultDrawBG(dev, p.maskDrawBuf)
	if err != nil {
		return err
	}
	p.maskDrawDefaultBG = defaultBG

	// Compile shaders and build fullscreen pipelines.
	seedMod, err := compileCachedWGSL(outlineSeedWGSL)
	if err != nil {
		return fmt.Errorf("render3d: compile selection outline seed shader: %w", err)
	}
	idSeedMod, err := compileCachedWGSL(outlineIDSeedWGSL)
	if err != nil {
		return fmt.Errorf("render3d: compile selection outline object-id seed shader: %w", err)
	}
	jfaMod, err := compileCachedWGSL(outlineJFAWGSL)
	if err != nil {
		return fmt.Errorf("render3d: compile selection outline JFA shader: %w", err)
	}
	compMod, err := compileCachedWGSL(outlineCompositeWGSL)
	if err != nil {
		return fmt.Errorf("render3d: compile selection outline composite shader: %w", err)
	}
	overlayMod, err := compileCachedWGSL(outlineOverlayWGSL)
	if err != nil {
		return fmt.Errorf("render3d: compile selection outline overlay shader: %w", err)
	}
	blitMod, err := compileCachedWGSL(outlineBlitWGSL)
	if err != nil {
		return fmt.Errorf("render3d: compile selection outline blit shader: %w", err)
	}

	mkFS := func(suffix string, mod *gpu.ShaderModule, entry string, lay *gpu.BindGroupLayout, fmtTarget gpu.TextureFormat, samples int, blend *gpu.BlendState) (*gpu.Pipeline, error) {
		return dev.CreatePipeline(p.baseScope, gpu.PipelineDesc{
			Label:       p.label + "." + suffix,
			Vertex:      gpu.ShaderStage{Module: mod, EntryPoint: "vs_outline_fs"},
			Fragment:    gpu.ShaderStage{Module: mod, EntryPoint: entry},
			Layouts:     []*gpu.BindGroupLayout{lay},
			Primitive:   gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, CullMode: gpu.CullNone},
			Targets:     []gpu.ColorTargetState{{Format: fmtTarget, Blend: blend, WriteMask: gpu.ColorWriteAll}},
			SampleCount: samples,
			Retained:    p.retained,
		})
	}

	if p.seedPipe, err = mkFS("seed.pipe", seedMod, "fs_outline_seed", p.seedLayout, gpu.FormatRGBA16Float, 1, nil); err != nil {
		return err
	}
	if p.idSeedPipe, err = mkFS("id_seed.pipe", idSeedMod, "fs_outline_id_seed", p.idSeedLayout, gpu.FormatRGBA16Float, 1, nil); err != nil {
		return err
	}
	if p.jfaPipe, err = mkFS("jfa.pipe", jfaMod, "fs_outline_jfa", p.jfaLayout, gpu.FormatRGBA16Float, 1, nil); err != nil {
		return err
	}
	if p.compositeColorPipe, err = mkFS("composite.pipe", compMod, "fs_outline_composite", p.compositeLayout, p.colorFormat, 1, nil); err != nil {
		return err
	}
	if p.overlayColorPipe, err = mkFS("overlay.pipe", overlayMod, "fs_outline_overlay", p.overlayLayout, p.colorFormat, int(p.sampleCount), gpu.BlendAlpha()); err != nil {
		return err
	}
	if p.blitColorPipe, err = mkFS("blit.pipe", blitMod, "fs_outline_blit", p.blitLayout, p.colorFormat, 1, nil); err != nil {
		return err
	}
	if p.outputFormat != p.colorFormat {
		if p.compositeOutPipe, err = mkFS("composite.out.pipe", compMod, "fs_outline_composite", p.compositeLayout, p.outputFormat, 1, nil); err != nil {
			return err
		}
		if p.overlayOutPipe, err = mkFS("overlay.out.pipe", overlayMod, "fs_outline_overlay", p.overlayLayout, p.outputFormat, int(p.sampleCount), gpu.BlendAlpha()); err != nil {
			return err
		}
		if p.blitOutPipe, err = mkFS("blit.out.pipe", blitMod, "fs_outline_blit", p.blitLayout, p.outputFormat, 1, nil); err != nil {
			return err
		}
	}
	return nil
}

func (p *SelectionOutlinePass) createDefaultDrawBG(dev *gpu.Device, buf *gpu.Buffer) (outlineCachedBG, error) {
	owner := childScope(p.cx)
	bg, err := dev.CreateBindGroupDesc(owner, gpu.BindGroupDesc{
		Label:  p.label + ".mask_draw.default.bg",
		Layout: p.maskDrawLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: buf, Size: outlineMaskDrawUniformSize},
			{Binding: 1, Texture: p.fallbackWhiteTex},
			{Binding: 2, Sampler: p.linearSamp},
		},
	})
	if err != nil {
		disposeScope(owner)
		return outlineCachedBG{}, err
	}
	return outlineCachedBG{bg: bg, owner: owner}, nil
}

func (p *SelectionOutlinePass) allocTargets(dev *gpu.Device) error {
	nextScope := childScope(p.cx)
	cleanupNext := func(rts []*gpu.RenderTarget, buf *gpu.Buffer, bgs ...*gpu.BindGroup) {
		for _, bg := range bgs {
			if bg != nil {
				_ = bg.Close()
			}
		}
		if buf != nil {
			_ = buf.Close()
		}
		for _, rt := range rts {
			if rt != nil {
				_ = rt.Close()
			}
		}
		disposeScope(nextScope)
	}

	maskRT, err := dev.CreateRenderTarget(nextScope, gpu.RenderTargetDesc{
		Label:       p.label + ".mask",
		Width:       p.width,
		Height:      p.height,
		ColorFormat: gpu.FormatRGBA8Unorm,
		SampleCount: 1,
		Retained:    p.retained,
	})
	if err != nil {
		cleanupNext(nil, nil)
		return err
	}
	var jfaRT [2]*gpu.RenderTarget
	for i := range 2 {
		jfaRT[i], err = dev.CreateRenderTarget(nextScope, gpu.RenderTargetDesc{
			Label:       fmt.Sprintf("%s.jfa.%d", p.label, i),
			Width:       p.width,
			Height:      p.height,
			ColorFormat: gpu.FormatRGBA16Float,
			SampleCount: 1,
			Retained:    p.retained,
		})
		if err != nil {
			cleanupNext([]*gpu.RenderTarget{maskRT, jfaRT[0], jfaRT[1]}, nil)
			return err
		}
	}

	// Pre-populate static JFA step slots: 1, 2, 4, 8, 16, 32, 64 pixels.
	stepBytes := uint64(outlineJFAStepSlotCount) * p.align
	stepData := make([]byte, stepBytes)
	invW := 1.0 / float32(p.width)
	invH := 1.0 / float32(p.height)
	for slot := range outlineJFAStepSlotCount {
		off := int(uint64(slot) * p.align)
		stepPx := float32(uint32(1) << uint(slot))
		postPutFloat32(stepData, off+0, stepPx)
		postPutFloat32(stepData, off+4, stepPx*invW)
		postPutFloat32(stepData, off+8, stepPx*invH)
		postPutFloat32(stepData, off+12, 0)
	}
	jfaStepBuf, err := dev.CreateBuffer(nextScope, gpu.BufferDesc{
		Label:    p.label + ".jfa_steps.u",
		Size:     stepBytes,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Data:     stepData,
		Retained: p.retained,
	})
	if err != nil {
		cleanupNext([]*gpu.RenderTarget{maskRT, jfaRT[0], jfaRT[1]}, nil)
		return err
	}

	var jfaStepBG [2]*gpu.BindGroup
	var overlayBG [2]*gpu.BindGroup
	for i := range 2 {
		jfaStepBG[i], err = dev.CreateBindGroupDesc(nextScope, gpu.BindGroupDesc{
			Label:  fmt.Sprintf("%s.jfa.%d.bg", p.label, i),
			Layout: p.jfaLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: jfaStepBuf, Size: outlineJFAStepUniformSize},
				{Binding: 1, Texture: jfaRT[i].Color},
				{Binding: 2, Sampler: p.nearestSamp},
			},
		})
		if err != nil {
			cleanupNext([]*gpu.RenderTarget{maskRT, jfaRT[0], jfaRT[1]}, jfaStepBuf, jfaStepBG[0], jfaStepBG[1], overlayBG[0], overlayBG[1])
			return err
		}
		overlayBG[i], err = dev.CreateBindGroupDesc(nextScope, gpu.BindGroupDesc{
			Label:  fmt.Sprintf("%s.overlay.%d.bg", p.label, i),
			Layout: p.overlayLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: p.compositeBuf, Size: outlineCompositeUniformSize},
				{Binding: 1, Texture: jfaRT[i].Color},
				{Binding: 2, Sampler: p.nearestSamp},
			},
		})
		if err != nil {
			cleanupNext([]*gpu.RenderTarget{maskRT, jfaRT[0], jfaRT[1]}, jfaStepBuf, jfaStepBG[0], jfaStepBG[1], overlayBG[0], overlayBG[1])
			return err
		}
	}

	// Allocation succeeded: release previous size-dependent resources and swap in.
	p.clearExternalBGCaches()
	oldScope := p.targetScope
	oldMaskRT := p.maskRT
	oldJFA := p.jfaRT
	oldStepBuf := p.jfaStepBuf
	oldJFAGroups := p.jfaStepBG
	oldOverlayGroups := p.overlayBG

	p.trackedTargets.release()
	p.targetScope = nextScope
	p.maskRT = maskRT
	p.jfaRT = jfaRT
	p.jfaStepBuf = jfaStepBuf
	p.jfaStepBG = jfaStepBG
	p.overlayBG = overlayBG
	p.maskEmpty = true
	p.maskCleared = false
	p.preparedOK = false

	p.trackedTargets.addRenderTarget(nil, p.label+".mask", outlineResourceOwner, p.width, p.height, gpu.FormatRGBA8Unorm, gpu.FormatUndefined, 1)
	p.trackedTargets.addRenderTarget(nil, p.label+".jfa.0", outlineResourceOwner, p.width, p.height, gpu.FormatRGBA16Float, gpu.FormatUndefined, 1)
	p.trackedTargets.addRenderTarget(nil, p.label+".jfa.1", outlineResourceOwner, p.width, p.height, gpu.FormatRGBA16Float, gpu.FormatUndefined, 1)
	p.trackedTargets.add(nil, GPUResource{
		Label: p.label + ".jfa_steps.u",
		Kind:  GPUResourceBuffer,
		Bytes: stepBytes,
		Owner: outlineResourceOwner,
	})

	_ = postCloseAll(
		oldJFAGroups[0], oldJFAGroups[1],
		oldOverlayGroups[0], oldOverlayGroups[1],
		oldStepBuf, oldMaskRT, oldJFA[0], oldJFA[1],
	)
	disposeScope(oldScope)
	return nil
}

func (p *SelectionOutlinePass) clearExternalBGCaches() {
	_ = p.cachedMaskSceneBG.close()
	p.cachedMaskSceneDepth = nil
	_ = p.cachedSeedBG.close()
	p.cachedSeedMask = nil
	p.cachedSeedMaskDepth = nil
	p.cachedSeedSceneDepth = nil
	_ = p.cachedIDSeedBG.close()
	p.cachedIDSeedTex = nil
	for i := range 2 {
		_ = p.cachedCompBG[i].close()
		p.cachedCompScene[i] = nil
	}
	_ = p.cachedBlitBG.close()
	p.cachedBlitScene = nil
}

// retireBG defers closing a replaced bind group so earlier draws in the same
// unsubmitted command encoder never suffer use-after-close. When BeginFrame() is
// not used, retired bind groups are bounded to outlineUnframedRetiredBGCap.
func (p *SelectionOutlinePass) retireBG(c outlineCachedBG) {
	if c.bg == nil && c.owner == nil {
		return
	}
	p.retiredBGs = append(p.retiredBGs, c)
	if !p.frameStarted && len(p.retiredBGs) > outlineUnframedRetiredBGCap {
		drop := len(p.retiredBGs) - outlineUnframedRetiredBGCap
		for i := range drop {
			_ = p.retiredBGs[i].close()
		}
		copy(p.retiredBGs, p.retiredBGs[drop:])
		for i := len(p.retiredBGs) - drop; i < len(p.retiredBGs); i++ {
			p.retiredBGs[i] = outlineCachedBG{}
		}
		p.retiredBGs = p.retiredBGs[:outlineUnframedRetiredBGCap]
	}
}

func (p *SelectionOutlinePass) pruneInvalidAlphaBGs() {
	for k, entry := range p.alphaDrawBGs {
		if !k.tex.Valid() || !k.samp.Valid() || !entry.bg.Valid() {
			p.retireBG(entry)
			delete(p.alphaDrawBGs, k)
		}
	}
}

func (p *SelectionOutlinePass) flushRetired() error {
	var err error
	for i := range p.retiredBGs {
		err = errors.Join(err, p.retiredBGs[i].close())
	}
	p.retiredBGs = p.retiredBGs[:0]
	for i := range p.retiredMaskBufs {
		rb := p.retiredMaskBufs[i]
		if rb.buf != nil {
			err = errors.Join(err, rb.buf.Close())
		}
		disposeScope(rb.scope)
		p.retiredMaskBufs[i] = outlineRetiredBuf{}
	}
	p.retiredMaskBufs = p.retiredMaskBufs[:0]
	if p.retiredTrackID != 0 {
		untrackGPUResource(p.retiredTrackID)
		p.retiredTrackID = 0
	}
	p.retiredBytes = 0
	return err
}

func (p *SelectionOutlinePass) retireMaskBuffer(buf *gpu.Buffer, scope *core.Scope, bytes uint64) {
	if buf == nil && scope == nil {
		return
	}
	p.retiredMaskBufs = append(p.retiredMaskBufs, outlineRetiredBuf{buf: buf, scope: scope, bytes: bytes})
	p.retiredBytes += bytes
	if p.retiredTrackID == 0 {
		p.retiredTrackID = trackGPUResource(nil, GPUResource{
			Label: p.label + ".retired",
			Kind:  GPUResourceBuffer,
			Bytes: p.retiredBytes,
			Owner: outlineResourceOwner,
		})
	} else {
		updateGPUResource(p.retiredTrackID, GPUResource{
			Label: p.label + ".retired",
			Kind:  GPUResourceBuffer,
			Bytes: p.retiredBytes,
			Owner: outlineResourceOwner,
		})
	}
}

// BeginFrame marks the start of a submitted frame: it resets dynamic uniform ring
// cursors, prunes stale alpha bind groups, and releases GPU resources retired by
// dynamic growth or texture switches on the previous frame.
func (p *SelectionOutlinePass) BeginFrame() {
	if !p.Valid() {
		return
	}
	p.pruneInvalidAlphaBGs()
	_ = p.flushRetired()
	p.maskSceneNext = 0
	p.maskDrawNext = 0
	p.seedNext = 0
	p.idSeedNext = 0
	p.compositeNext = 0
	p.frameStarted = true
}

// ClearMask resets the internal selection mask to empty so subsequent [SelectionOutlinePass.Apply]
// calls pass through unchanged and [SelectionOutlinePass.Composite] becomes a no-op.
func (p *SelectionOutlinePass) ClearMask() {
	if !p.Valid() {
		return
	}
	p.maskEmpty = true
	p.preparedOK = false
}

// Options returns the active normalized [SelectionOutlineOptions].
func (p *SelectionOutlinePass) Options() SelectionOutlineOptions {
	if p == nil {
		return SelectionOutlineOptions{}
	}
	return p.opts
}

// SetOptions validates and updates the runtime style parameters (colors, thickness,
// strength, glow, depth bias, pulse timing, and reversed-Z mode). Explicit all-zero
// colors are preserved so callers can mute both edges. Use [SelectionOutlinePass.Resize]
// to change viewport dimensions.
func (p *SelectionOutlinePass) SetOptions(opts SelectionOutlineOptions) error {
	if !p.Valid() {
		return fmt.Errorf("%w: selection outline pass is not valid", ErrInvalidPostProcess)
	}
	if err := opts.validateStyle(); err != nil {
		return err
	}
	norm := opts.normalizeStyle(false)
	p.opts.VisibleEdgeColor = norm.VisibleEdgeColor
	p.opts.HiddenEdgeColor = norm.HiddenEdgeColor
	p.opts.EdgeThickness = norm.EdgeThickness
	p.opts.EdgeStrength = norm.EdgeStrength
	p.opts.EdgeGlow = norm.EdgeGlow
	p.opts.DepthBias = norm.DepthBias
	p.opts.PulsePeriod = norm.PulsePeriod
	p.opts.PulseTime = norm.PulseTime
	p.opts.ReversedZ = opts.ReversedZ
	return nil
}

// SetReversedZ updates whether depth occlusion comparisons expect reversed-Z [1, 0] depth.
func (p *SelectionOutlinePass) SetReversedZ(reversedZ bool) {
	if !p.Valid() {
		return
	}
	p.opts.ReversedZ = reversedZ
}

// Width returns the pass width in pixels.
func (p *SelectionOutlinePass) Width() uint32 {
	if p == nil {
		return 0
	}
	return p.width
}

// Height returns the pass height in pixels.
func (p *SelectionOutlinePass) Height() uint32 {
	if p == nil {
		return 0
	}
	return p.height
}

// ColorFormat returns the resolved color format.
func (p *SelectionOutlinePass) ColorFormat() gpu.TextureFormat {
	if p == nil {
		return gpu.FormatUndefined
	}
	return p.colorFormat
}

// OutputFormat returns the resolved alternate destination format.
func (p *SelectionOutlinePass) OutputFormat() gpu.TextureFormat {
	if p == nil {
		return gpu.FormatUndefined
	}
	return p.outputFormat
}

// SampleCount returns the MSAA sample count configured for [SelectionOutlinePass.Composite].
func (p *SelectionOutlinePass) SampleCount() uint32 {
	if p == nil {
		return 0
	}
	return p.sampleCount
}

// ReversedZ reports whether depth comparisons use reversed-Z [1, 0].
func (p *SelectionOutlinePass) ReversedZ() bool {
	if p == nil {
		return false
	}
	return p.opts.ReversedZ
}

// MaskTexture returns the internal RGBA8Unorm silhouette mask texture populated by
// [SelectionOutlinePass.RenderMask] (R=selected, G=visible, B=occluded, A=selected).
func (p *SelectionOutlinePass) MaskTexture() *gpu.Texture {
	if !p.Valid() || p.maskRT == nil {
		return nil
	}
	return p.maskRT.Color
}

// Valid reports whether p is open, its owning scope is live, and its GPU resources belong to a live device.
func (p *SelectionOutlinePass) Valid() bool {
	if p == nil || p.closed || p.dev == nil || p.dev.IsLost() {
		return false
	}
	if p.cx != nil && p.cx.Disposed() {
		return false
	}
	if !p.nearestSamp.Valid() || !p.linearSamp.Valid() || !p.fallbackWhiteTex.Valid() || !p.fallbackDepthTex.Valid() {
		return false
	}
	if !p.maskCamLayout.Valid() || !p.maskSkinLayout.Valid() {
		return false
	}
	if !p.maskSceneBuf.Valid() || !p.maskDrawBuf.Valid() || !p.seedBuf.Valid() || !p.idSeedBuf.Valid() || !p.compositeBuf.Valid() {
		return false
	}
	if !p.seedPipe.Valid() || !p.idSeedPipe.Valid() || !p.jfaPipe.Valid() ||
		!p.compositeColorPipe.Valid() || !p.overlayColorPipe.Valid() || !p.blitColorPipe.Valid() {
		return false
	}
	if p.outputFormat != p.colorFormat {
		if !p.compositeOutPipe.Valid() || !p.overlayOutPipe.Valid() || !p.blitOutPipe.Valid() {
			return false
		}
	}
	if !p.maskRT.Valid() || !p.jfaRT[0].Valid() || !p.jfaRT[1].Valid() || !p.jfaStepBuf.Valid() {
		return false
	}
	if !p.jfaStepBG[0].Valid() || !p.jfaStepBG[1].Valid() || !p.overlayBG[0].Valid() || !p.overlayBG[1].Valid() {
		return false
	}
	return true
}

func (p *SelectionOutlinePass) checkEpoch() {
	if p.dev == nil {
		return
	}
	if ep := p.dev.Epoch(); ep != p.devEpoch {
		p.devEpoch = ep
		p.maskEmpty = true
		p.maskCleared = false
		p.preparedOK = false
		p.maskSceneNext = 0
		p.maskDrawNext = 0
		p.seedNext = 0
		p.idSeedNext = 0
		p.compositeNext = 0
		white := [4]byte{255, 255, 255, 255}
		if p.fallbackWhiteTex.Valid() {
			p.dev.WriteTextureMip(p.fallbackWhiteTex, 0, 0, white[:], 4)
		}
		_ = p.flushRetired()
		p.clearExternalBGCaches()
		for k, entry := range p.alphaDrawBGs {
			_ = entry.close()
			delete(p.alphaDrawBGs, k)
		}
	}
}

// Resize recreates p's size-dependent offscreen mask and JFA distance-field targets
// inside an isolated child scope so resizing never accumulates stale scope cleanups.
func (p *SelectionOutlinePass) Resize(dev *gpu.Device, width, height uint32) error {
	if !p.Valid() {
		return fmt.Errorf("%w: selection outline pass is not valid", ErrInvalidPostProcess)
	}
	if err := postValidateSize(width, height); err != nil {
		return err
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if dev != p.dev {
		return fmt.Errorf("%w: resize device does not match pass device", ErrInvalidPostProcess)
	}
	if p.width == width && p.height == height {
		return nil
	}
	prevW, prevH := p.width, p.height
	p.width, p.height = width, height
	p.opts.Width, p.opts.Height = width, height
	if err := p.allocTargets(dev); err != nil {
		p.width, p.height = prevW, prevH
		p.opts.Width, p.opts.Height = prevW, prevH
		return err
	}
	return nil
}

func (p *SelectionOutlinePass) resolveCallOpts(override []SelectionOutlineOptions) (SelectionOutlineOptions, error) {
	if len(override) == 0 {
		return p.opts, nil
	}
	if len(override) > 1 {
		return SelectionOutlineOptions{}, fmt.Errorf("%w: at most one SelectionOutlineOptions override may be passed", ErrInvalidPostProcess)
	}
	o := override[0]
	if err := o.validateStyle(); err != nil {
		return SelectionOutlineOptions{}, err
	}
	norm := o.normalizeStyle(false)
	norm.Width = p.width
	norm.Height = p.height
	norm.ColorFormat = p.colorFormat
	norm.OutputFormat = p.outputFormat
	norm.SampleCount = p.sampleCount
	// Preserve the pass's configured ReversedZ so style-only overrides do not flip depth direction.
	norm.ReversedZ = p.opts.ReversedZ
	return norm, nil
}

// ============================================================================
// Built-in Mask Pass (Static, Open/Non-Watertight, Alpha-Masked, Skinned, Instanced)
// ============================================================================

func maskBlendState() *gpu.BlendState {
	return &gpu.BlendState{
		Color: gpu.BlendComponent{SrcFactor: gpu.BlendOne, DstFactor: gpu.BlendOne, Operation: gpu.BlendAdd},
		Alpha: gpu.BlendComponent{SrcFactor: gpu.BlendOne, DstFactor: gpu.BlendOne, Operation: gpu.BlendAdd},
	}
}

// PrepareMaskPipelines pre-compiles the static, instanced, and optionally skinned
// silhouette mask pipelines so the first [SelectionOutlinePass.RenderMask] call
// incurs zero pipeline compilation. Pipelines use p's canonical camera and skin
// layouts (matching [CameraBuffer] and [GPUSkinPalette]) and are shared across all
// camera buffers and skin palettes without per-draw pipeline replacement.
func (p *SelectionOutlinePass) PrepareMaskPipelines(camLayout, skinLayout *gpu.BindGroupLayout) error {
	if !p.Valid() {
		return fmt.Errorf("%w: selection outline pass is not valid", ErrInvalidPostProcess)
	}
	if camLayout == nil || !camLayout.Valid() {
		return fmt.Errorf("%w: invalid camera bind group layout", ErrInvalidPostProcess)
	}
	if skinLayout != nil && !skinLayout.Valid() {
		return fmt.Errorf("%w: invalid skin bind group layout", ErrInvalidPostProcess)
	}
	return p.ensureMaskPipelines(skinLayout != nil)
}

func (p *SelectionOutlinePass) ensureMaskPipelines(needSkinned bool) error {
	if !p.maskStaticPipe.Valid() || !p.maskInstancedPipe.Valid() {
		staticMod, err := compileCachedWGSL(outlineMaskStaticWGSL)
		if err != nil {
			return fmt.Errorf("render3d: compile selection outline static mask shader: %w", err)
		}
		instMod, err := compileCachedWGSL(outlineMaskInstancedWGSL)
		if err != nil {
			return fmt.Errorf("render3d: compile selection outline instanced mask shader: %w", err)
		}
		layouts := []*gpu.BindGroupLayout{p.maskCamLayout, p.maskSceneLayout, p.maskDrawLayout}
		staticPipe, err := p.dev.CreatePipeline(p.baseScope, gpu.PipelineDesc{
			Label:         p.label + ".mask.static",
			Vertex:        gpu.ShaderStage{Module: staticMod, EntryPoint: "vs_outline_mask"},
			Fragment:      gpu.ShaderStage{Module: staticMod, EntryPoint: "fs_outline_mask"},
			Layouts:       layouts,
			VertexBuffers: []gpu.VertexBufferLayout{MeshVertexLayout()},
			Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
			Targets:       []gpu.ColorTargetState{{Format: gpu.FormatRGBA8Unorm, Blend: maskBlendState(), WriteMask: gpu.ColorWriteAll}},
			SampleCount:   1,
			Retained:      p.retained,
		})
		if err != nil {
			return err
		}
		instPipe, err := p.dev.CreatePipeline(p.baseScope, gpu.PipelineDesc{
			Label:         p.label + ".mask.instanced",
			Vertex:        gpu.ShaderStage{Module: instMod, EntryPoint: "vs_outline_mask_inst"},
			Fragment:      gpu.ShaderStage{Module: instMod, EntryPoint: "fs_outline_mask"},
			Layouts:       layouts,
			VertexBuffers: []gpu.VertexBufferLayout{MeshVertexLayout(), InstancedMeshLayout()},
			Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
			Targets:       []gpu.ColorTargetState{{Format: gpu.FormatRGBA8Unorm, Blend: maskBlendState(), WriteMask: gpu.ColorWriteAll}},
			SampleCount:   1,
			Retained:      p.retained,
		})
		if err != nil {
			_ = staticPipe.Close()
			return err
		}
		p.maskStaticPipe = staticPipe
		p.maskInstancedPipe = instPipe
	}

	if needSkinned && !p.maskSkinnedPipe.Valid() {
		skinMod, err := compileCachedWGSL(outlineMaskSkinnedWGSL)
		if err != nil {
			return fmt.Errorf("render3d: compile selection outline skinned mask shader: %w", err)
		}
		layouts := []*gpu.BindGroupLayout{p.maskCamLayout, p.maskSceneLayout, p.maskDrawLayout, p.maskSkinLayout}
		skinPipe, err := p.dev.CreatePipeline(p.baseScope, gpu.PipelineDesc{
			Label:         p.label + ".mask.skinned",
			Vertex:        gpu.ShaderStage{Module: skinMod, EntryPoint: "vs_outline_mask_skinned"},
			Fragment:      gpu.ShaderStage{Module: skinMod, EntryPoint: "fs_outline_mask"},
			Layouts:       layouts,
			VertexBuffers: []gpu.VertexBufferLayout{SkinnedVertexLayout()},
			Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
			Targets:       []gpu.ColorTargetState{{Format: gpu.FormatRGBA8Unorm, Blend: maskBlendState(), WriteMask: gpu.ColorWriteAll}},
			SampleCount:   1,
			Retained:      p.retained,
		})
		if err != nil {
			return err
		}
		p.maskSkinnedPipe = skinPipe
	}
	return nil
}

func (p *SelectionOutlinePass) ensureMaskSceneBG(depthTex *gpu.Texture) (*gpu.BindGroup, error) {
	bindDepth := p.fallbackDepthTex
	if depthTex != nil {
		bindDepth = depthTex
	}
	if p.cachedMaskSceneDepth == bindDepth && p.cachedMaskSceneBG.bg.Valid() {
		return p.cachedMaskSceneBG.bg, nil
	}
	owner := childScope(p.cx)
	bg, err := p.dev.CreateBindGroupDesc(owner, gpu.BindGroupDesc{
		Label:  p.label + ".mask_scene.bg",
		Layout: p.maskSceneLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: p.maskSceneBuf, Size: outlineMaskSceneUniformSize},
			{Binding: 1, Texture: bindDepth},
			{Binding: 2, Sampler: p.nearestSamp},
		},
	})
	if err != nil {
		disposeScope(owner)
		return nil, err
	}
	p.retireBG(p.cachedMaskSceneBG)
	p.cachedMaskSceneDepth = bindDepth
	p.cachedMaskSceneBG = outlineCachedBG{bg: bg, owner: owner}
	return bg, nil
}

func (p *SelectionOutlinePass) ensureMaskDrawBG(tex *gpu.Texture, samp *gpu.Sampler) (*gpu.BindGroup, error) {
	if tex == nil {
		if !p.maskDrawDefaultBG.bg.Valid() {
			nextBG, err := p.createDefaultDrawBG(p.dev, p.maskDrawBuf)
			if err != nil {
				return nil, err
			}
			p.retireBG(p.maskDrawDefaultBG)
			p.maskDrawDefaultBG = nextBG
		}
		return p.maskDrawDefaultBG.bg, nil
	}
	if samp == nil {
		samp = p.linearSamp
	}
	key := outlineAlphaBGKey{tex: tex, samp: samp}
	if entry, ok := p.alphaDrawBGs[key]; ok && entry.bg.Valid() {
		return entry.bg, nil
	}
	p.pruneInvalidAlphaBGs()
	owner := childScope(p.cx)
	bg, err := p.dev.CreateBindGroupDesc(owner, gpu.BindGroupDesc{
		Label:  p.label + ".mask_draw.alpha.bg",
		Layout: p.maskDrawLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: p.maskDrawBuf, Size: outlineMaskDrawUniformSize},
			{Binding: 1, Texture: tex},
			{Binding: 2, Sampler: samp},
		},
	})
	if err != nil {
		disposeScope(owner)
		return nil, err
	}
	if prev, ok := p.alphaDrawBGs[key]; ok {
		p.retireBG(prev)
	}
	p.alphaDrawBGs[key] = outlineCachedBG{bg: bg, owner: owner}
	return bg, nil
}

func (p *SelectionOutlinePass) writeMaskSceneSlot(hasDepth bool) uint32 {
	if p.maskSceneNext >= outlineMaskSceneRingCap {
		p.maskSceneNext = 0
	}
	slot := p.maskSceneNext
	p.maskSceneNext++
	off := uint64(slot) * p.align

	buf := p.maskSceneScratch[:]
	postPutFloat32(buf, 0, 1.0/float32(p.width))
	postPutFloat32(buf, 4, 1.0/float32(p.height))
	postPutFloat32(buf, 8, p.opts.DepthBias)
	if p.opts.ReversedZ {
		postPutFloat32(buf, 12, 1.0)
	} else {
		postPutFloat32(buf, 12, 0.0)
	}
	if hasDepth {
		postPutFloat32(buf, 16, 1.0)
	} else {
		postPutFloat32(buf, 16, 0.0)
	}
	postPutFloat32(buf, 20, 0.0)
	postPutFloat32(buf, 24, 0.0)
	postPutFloat32(buf, 28, 0.0)
	p.dev.WriteBuffer(p.maskSceneBuf, off, buf)
	return uint32(off)
}

func (p *SelectionOutlinePass) growMaskDrawBuffer() error {
	newCap := p.maskDrawCap * 2
	if newCap < outlineMaskDrawInitialCap {
		newCap = outlineMaskDrawInitialCap
	}
	newBytes := uint64(newCap) * p.maskDrawStride

	// Allocate replacement buffer and default bind group atomically before mutating state.
	nextScope := childScope(p.cx)
	newBuf, err := p.dev.CreateBuffer(nextScope, gpu.BufferDesc{
		Label:    p.label + ".mask_draw.u",
		Size:     newBytes,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Retained: p.retained,
	})
	if err != nil {
		disposeScope(nextScope)
		return err
	}
	newDefaultBG, err := p.createDefaultDrawBG(p.dev, newBuf)
	if err != nil {
		_ = newBuf.Close()
		disposeScope(nextScope)
		return err
	}

	oldBuf := p.maskDrawBuf
	oldScope := p.maskDrawScope
	oldBytes := uint64(p.maskDrawCap) * p.maskDrawStride
	oldDefaultBG := p.maskDrawDefaultBG

	p.maskDrawBuf = newBuf
	p.maskDrawScope = nextScope
	p.maskDrawDefaultBG = newDefaultBG
	p.maskDrawCap = newCap
	p.maskDrawNext = 0
	updateGPUResource(p.maskDrawTrack, GPUResource{
		Label: p.label + ".mask_draw.u",
		Kind:  GPUResourceBuffer,
		Bytes: newBytes,
		Owner: outlineResourceOwner,
	})

	// Retire old bind groups and buffer so earlier draws in the same encoder remain valid.
	p.retireBG(oldDefaultBG)
	for k, entry := range p.alphaDrawBGs {
		p.retireBG(entry)
		delete(p.alphaDrawBGs, k)
	}
	p.retireMaskBuffer(oldBuf, oldScope, oldBytes)
	return nil
}

func (p *SelectionOutlinePass) writeMaskDrawSlot(inPassCount int, model math3d.Mat4, cutoff, factor float32, hasAlphaTex bool) (uint32, error) {
	if p.maskDrawNext >= p.maskDrawCap {
		if !p.frameStarted && inPassCount < p.maskDrawCap {
			// Caller omitted BeginFrame(): ring-wrap slots across frames without unbounded growth,
			// while still growing whenever a single mask pass exceeds maskDrawCap items.
			p.maskDrawNext = 0
		} else {
			if err := p.growMaskDrawBuffer(); err != nil {
				return 0, err
			}
		}
	}
	slot := p.maskDrawNext
	p.maskDrawNext++
	off := uint64(slot) * p.maskDrawStride

	if model == (math3d.Mat4{}) {
		model = math3d.Mat4Identity()
	}
	buf := p.maskDrawScratch[:]
	postPutMat4(buf, 0, model)
	postPutFloat32(buf, 64, cutoff)
	postPutFloat32(buf, 68, factor)
	if hasAlphaTex {
		postPutFloat32(buf, 72, 1.0)
	} else {
		postPutFloat32(buf, 72, 0.0)
	}
	postPutFloat32(buf, 76, 0.0)
	p.dev.WriteBuffer(p.maskDrawBuf, off, buf)
	return uint32(off), nil
}

// SelectionOutlineMaskPass is an open silhouette mask render pass returned by
// [SelectionOutlinePass.BeginMaskPass]. Call [SelectionOutlineMaskPass.DrawItem]
// for each selected mesh and finish with [SelectionOutlineMaskPass.End].
type SelectionOutlineMaskPass struct {
	owner      *SelectionOutlinePass
	pass       *gpu.RenderPass
	cam        *CameraBuffer
	sceneBG    *gpu.BindGroup
	sceneOff   uint32
	activePipe *gpu.Pipeline
	drawnCount int
	ended      bool
}

// BeginMaskPass opens the internal silhouette mask render pass on rec, clearing the
// mask to transparent black and binding cam and optional single-sampled sceneDepth
// (for visible vs depth-occluded classification). Pass sceneDepth == nil to treat
// all selected pixels as visible.
func (p *SelectionOutlinePass) BeginMaskPass(rec RenderPassRecorder, cam *CameraBuffer, sceneDepth *gpu.Texture) (*SelectionOutlineMaskPass, error) {
	if !p.Valid() {
		return nil, fmt.Errorf("%w: selection outline pass is not valid", ErrInvalidPostProcess)
	}
	if isNilOutlineRecorder(rec) {
		return nil, fmt.Errorf("%w: nil render pass recorder", ErrInvalidPostProcess)
	}
	if cam == nil || cam.Layout() == nil || !cam.Layout().Valid() || cam.BindGroup() == nil || !cam.BindGroup().Valid() {
		return nil, fmt.Errorf("%w: invalid camera buffer", ErrInvalidPostProcess)
	}
	if err := p.checkDepthTex("scene depth", sceneDepth); err != nil {
		return nil, err
	}
	p.checkEpoch()
	if err := p.ensureMaskPipelines(false); err != nil {
		return nil, err
	}
	sceneBG, err := p.ensureMaskSceneBG(sceneDepth)
	if err != nil {
		return nil, err
	}
	sceneOff := p.writeMaskSceneSlot(sceneDepth != nil)

	p.att[0] = gpu.ColorAttachment{
		Texture:    p.maskRT.Color,
		LoadOp:     gpu.LoadClear,
		StoreOp:    gpu.StoreStore,
		ClearColor: core.RGBA(0, 0),
	}
	pass := rec.BeginRenderPass(gpu.RenderPassDesc{
		Label:            p.label + ".mask",
		ColorAttachments: p.att[:],
	})
	if pass == nil {
		return nil, fmt.Errorf("%w: failed to begin selection outline mask pass", ErrInvalidPostProcess)
	}
	p.maskEmpty = true
	p.maskCleared = true
	p.preparedOK = false
	return &SelectionOutlineMaskPass{
		owner:    p,
		pass:     pass,
		cam:      cam,
		sceneBG:  sceneBG,
		sceneOff: sceneOff,
	}, nil
}

// DrawItem records one selected static, alpha-masked, skinned, or instanced mesh into mp.
func (mp *SelectionOutlineMaskPass) DrawItem(item SelectionOutlineMaskItem) error {
	if mp == nil || mp.ended || mp.owner == nil || mp.pass == nil || !mp.owner.Valid() {
		return fmt.Errorf("%w: selection outline mask pass is not active", ErrInvalidPostProcess)
	}
	p := mp.owner

	isSkinned := item.SkinnedMesh != nil
	if isSkinned && item.Mesh != nil {
		return fmt.Errorf("%w: SelectionOutlineMaskItem cannot set both Mesh and SkinnedMesh", ErrInvalidPostProcess)
	}
	if isSkinned && item.Instances != nil {
		return fmt.Errorf("%w: SelectionOutlineMaskItem cannot combine SkinnedMesh with Instances", ErrInvalidPostProcess)
	}
	if !isSkinned && item.Mesh == nil {
		return nil
	}
	if isSkinned {
		if !item.SkinnedMesh.Valid() {
			return nil
		}
		if item.SkinPalette == nil || !item.SkinPalette.Valid() {
			return fmt.Errorf("%w: skinned mask item requires a valid SkinPalette", ErrInvalidPostProcess)
		}
		if err := p.ensureMaskPipelines(true); err != nil {
			return err
		}
	} else {
		if !item.Mesh.Valid() {
			return nil
		}
		if item.Instances != nil {
			if !item.Instances.Valid() || item.InstanceCount == 0 {
				return nil
			}
			instCount := item.Instances.Count()
			if item.InstanceFirst >= instCount || item.InstanceCount > instCount-item.InstanceFirst {
				return nil
			}
		}
	}

	cutoff := item.AlphaCutoff
	if !finite(cutoff) || cutoff < 0 {
		return fmt.Errorf("%w: mask item AlphaCutoff %v must be finite and >= 0", ErrInvalidPostProcess, cutoff)
	}
	factor := item.AlphaFactor
	if !finite(factor) || factor < 0 {
		return fmt.Errorf("%w: mask item AlphaFactor %v must be finite and >= 0", ErrInvalidPostProcess, factor)
	}
	if factor == 0 {
		factor = 1.0
	}

	var alphaRawTex *gpu.Texture
	var alphaRawSamp *gpu.Sampler
	if item.AlphaTexture != nil {
		if !item.AlphaTexture.Valid() {
			return fmt.Errorf("%w: mask item AlphaTexture is not valid", ErrInvalidPostProcess)
		}
		alphaRawTex = item.AlphaTexture.Texture()
		if item.AlphaSampler != nil {
			if !item.AlphaSampler.Valid() {
				return fmt.Errorf("%w: mask item AlphaSampler is not valid", ErrInvalidPostProcess)
			}
			alphaRawSamp = item.AlphaSampler.Sampler()
		}
	}

	drawOff, err := p.writeMaskDrawSlot(mp.drawnCount, item.Model, cutoff, factor, alphaRawTex != nil)
	if err != nil {
		return err
	}
	drawBG, err := p.ensureMaskDrawBG(alphaRawTex, alphaRawSamp)
	if err != nil {
		return err
	}

	var pipe *gpu.Pipeline
	switch {
	case isSkinned:
		pipe = p.maskSkinnedPipe
	case item.Instances != nil:
		pipe = p.maskInstancedPipe
	default:
		pipe = p.maskStaticPipe
	}

	if mp.activePipe != pipe {
		mp.pass.SetPipeline(pipe)
		mp.pass.SetBindGroup(CameraGroup, mp.cam.BindGroup())
		mp.pass.SetBindGroup(1, mp.sceneBG, mp.sceneOff)
		mp.activePipe = pipe
	}
	mp.pass.SetBindGroup(2, drawBG, drawOff)

	switch {
	case isSkinned:
		mp.pass.SetBindGroup(3, item.SkinPalette.BindGroup())
		item.SkinnedMesh.Draw(mp.pass)
	case item.Instances != nil:
		item.Mesh.DrawInstanced(mp.pass, item.Instances, item.InstanceFirst, item.InstanceCount)
	default:
		item.Mesh.Draw(mp.pass)
	}

	mp.drawnCount++
	p.maskEmpty = false
	p.maskCleared = false
	return nil
}

// End closes the mask render pass. It is safe to call more than once.
func (mp *SelectionOutlineMaskPass) End() {
	if mp == nil || mp.ended {
		return
	}
	mp.ended = true
	if mp.pass != nil {
		mp.pass.End()
		mp.pass = nil
	}
}

// RenderMask renders items into p's internal silhouette mask texture in a single
// pass, sampling optional single-sampled sceneDepth to classify visible vs
// depth-occluded pixels. When items is empty, p marks the mask empty (clearing
// the mask texture once if previously drawn) so subsequent [SelectionOutlinePass.Apply]
// passes through cleanly.
func (p *SelectionOutlinePass) RenderMask(rec RenderPassRecorder, cam *CameraBuffer, sceneDepth *gpu.Texture, items []SelectionOutlineMaskItem) error {
	if !p.Valid() {
		return fmt.Errorf("%w: selection outline pass is not valid", ErrInvalidPostProcess)
	}
	if isNilOutlineRecorder(rec) {
		return fmt.Errorf("%w: nil render pass recorder", ErrInvalidPostProcess)
	}
	if len(items) == 0 {
		p.maskEmpty = true
		p.preparedOK = false
		if !p.maskCleared {
			p.att[0] = gpu.ColorAttachment{
				Texture:    p.maskRT.Color,
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGBA(0, 0),
			}
			pass := rec.BeginRenderPass(gpu.RenderPassDesc{
				Label:            p.label + ".mask.clear",
				ColorAttachments: p.att[:],
			})
			if pass != nil {
				pass.End()
			}
			p.maskCleared = true
		}
		return nil
	}

	pushDebugGroup(rec, p.label+".mask")
	defer popDebugGroup(rec)

	mp, err := p.BeginMaskPass(rec, cam, sceneDepth)
	if err != nil {
		return err
	}
	defer mp.End()

	for _, item := range items {
		if err := mp.DrawItem(item); err != nil {
			return err
		}
	}
	return nil
}

// ============================================================================
// Jump Flood Distance Field & Composite / Direct Overlay
// ============================================================================

func (p *SelectionOutlinePass) writeSeedSlot(opts SelectionOutlineOptions, compareDepth bool) uint32 {
	if p.seedNext >= outlineSeedRingCap {
		p.seedNext = 0
	}
	slot := p.seedNext
	p.seedNext++
	off := uint64(slot) * p.align

	buf := p.seedScratch[:]
	postPutFloat32(buf, 0, opts.DepthBias)
	if opts.ReversedZ {
		postPutFloat32(buf, 4, 1.0)
	} else {
		postPutFloat32(buf, 4, 0.0)
	}
	if compareDepth {
		postPutFloat32(buf, 8, 1.0)
	} else {
		postPutFloat32(buf, 8, 0.0)
	}
	postPutFloat32(buf, 12, 0.0)
	p.dev.WriteBuffer(p.seedBuf, off, buf)
	return uint32(off)
}

func (p *SelectionOutlinePass) ensureSeedBG(maskTex, maskDepth, sceneDepth *gpu.Texture) (*gpu.BindGroup, error) {
	bindMD := p.fallbackDepthTex
	bindSD := p.fallbackDepthTex
	if maskDepth != nil && sceneDepth != nil {
		bindMD = maskDepth
		bindSD = sceneDepth
	}
	if p.cachedSeedMask == maskTex && p.cachedSeedMaskDepth == bindMD && p.cachedSeedSceneDepth == bindSD && p.cachedSeedBG.bg.Valid() {
		return p.cachedSeedBG.bg, nil
	}
	owner := childScope(p.cx)
	bg, err := p.dev.CreateBindGroupDesc(owner, gpu.BindGroupDesc{
		Label:  p.label + ".seed.bg",
		Layout: p.seedLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: p.seedBuf, Size: outlineSeedUniformSize},
			{Binding: 1, Texture: maskTex},
			{Binding: 2, Texture: bindMD},
			{Binding: 3, Texture: bindSD},
			{Binding: 4, Sampler: p.nearestSamp},
		},
	})
	if err != nil {
		disposeScope(owner)
		return nil, err
	}
	p.retireBG(p.cachedSeedBG)
	p.cachedSeedMask = maskTex
	p.cachedSeedMaskDepth = bindMD
	p.cachedSeedSceneDepth = bindSD
	p.cachedSeedBG = outlineCachedBG{bg: bg, owner: owner}
	return bg, nil
}

func (p *SelectionOutlinePass) writeIDSeedSlot(ids []core.Color, isSRGB bool) uint32 {
	if p.idSeedNext >= outlineIDSeedRingCap {
		p.idSeedNext = 0
	}
	slot := p.idSeedNext
	p.idSeedNext++
	off := uint64(slot) * p.idSeedStride

	buf := p.idSeedScratch[:]
	clear(buf)
	n := min(len(ids), MaxSelectionOutlineIDs)
	postPutFloat32(buf, 0, float32(n))
	if isSRGB {
		postPutFloat32(buf, 4, 1.0)
	}
	for i := range n {
		c := uint32(ids[i])
		r := float32((c>>24)&0xff) / 255.0
		g := float32((c>>16)&0xff) / 255.0
		b := float32((c>>8)&0xff) / 255.0
		base := 16 + i*16
		postPutFloat32(buf, base+0, r)
		postPutFloat32(buf, base+4, g)
		postPutFloat32(buf, base+8, b)
		postPutFloat32(buf, base+12, 1.0)
	}
	p.dev.WriteBuffer(p.idSeedBuf, off, buf)
	return uint32(off)
}

func (p *SelectionOutlinePass) ensureIDSeedBG(idTex *gpu.Texture) (*gpu.BindGroup, error) {
	if p.cachedIDSeedTex == idTex && p.cachedIDSeedBG.bg.Valid() {
		return p.cachedIDSeedBG.bg, nil
	}
	owner := childScope(p.cx)
	bg, err := p.dev.CreateBindGroupDesc(owner, gpu.BindGroupDesc{
		Label:  p.label + ".id_seed.bg",
		Layout: p.idSeedLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: p.idSeedBuf, Size: outlineIDSeedUniformSize},
			{Binding: 1, Texture: idTex},
			{Binding: 2, Sampler: p.nearestSamp},
		},
	})
	if err != nil {
		disposeScope(owner)
		return nil, err
	}
	p.retireBG(p.cachedIDSeedBG)
	p.cachedIDSeedTex = idTex
	p.cachedIDSeedBG = outlineCachedBG{bg: bg, owner: owner}
	return bg, nil
}

func (p *SelectionOutlinePass) writeCompositeSlot(opts SelectionOutlineOptions) uint32 {
	if p.compositeNext >= outlineCompositeRingCap {
		p.compositeNext = 0
	}
	slot := p.compositeNext
	p.compositeNext++
	off := uint64(slot) * p.align

	buf := p.compositeScratch[:]
	for i := range 4 {
		postPutFloat32(buf, i*4, opts.VisibleEdgeColor[i])
		postPutFloat32(buf, 16+i*4, opts.HiddenEdgeColor[i])
	}
	postPutFloat32(buf, 32, opts.EdgeThickness)
	postPutFloat32(buf, 36, opts.EdgeStrength)
	postPutFloat32(buf, 40, opts.EdgeGlow)
	postPutFloat32(buf, 44, opts.effectiveGlowRadius())
	postPutFloat32(buf, 48, opts.pulseScale())
	postPutFloat32(buf, 52, 0.0)
	postPutFloat32(buf, 56, 0.0)
	postPutFloat32(buf, 60, 0.0)
	p.dev.WriteBuffer(p.compositeBuf, off, buf)
	return uint32(off)
}

func (p *SelectionOutlinePass) ensureCompositeBG(sceneColor *gpu.Texture, jfaIdx int) (*gpu.BindGroup, error) {
	if p.cachedCompScene[jfaIdx] == sceneColor && p.cachedCompBG[jfaIdx].bg.Valid() {
		return p.cachedCompBG[jfaIdx].bg, nil
	}
	jfaTex := p.jfaRT[jfaIdx].Color
	owner := childScope(p.cx)
	bg, err := p.dev.CreateBindGroupDesc(owner, gpu.BindGroupDesc{
		Label:  fmt.Sprintf("%s.composite.%d.bg", p.label, jfaIdx),
		Layout: p.compositeLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: p.compositeBuf, Size: outlineCompositeUniformSize},
			{Binding: 1, Texture: sceneColor},
			{Binding: 2, Texture: jfaTex},
			{Binding: 3, Sampler: p.nearestSamp},
		},
	})
	if err != nil {
		disposeScope(owner)
		return nil, err
	}
	p.retireBG(p.cachedCompBG[jfaIdx])
	p.cachedCompScene[jfaIdx] = sceneColor
	p.cachedCompBG[jfaIdx] = outlineCachedBG{bg: bg, owner: owner}
	return bg, nil
}

func (p *SelectionOutlinePass) ensureBlitBG(sceneColor *gpu.Texture) (*gpu.BindGroup, error) {
	if p.cachedBlitScene == sceneColor && p.cachedBlitBG.bg.Valid() {
		return p.cachedBlitBG.bg, nil
	}
	owner := childScope(p.cx)
	bg, err := p.dev.CreateBindGroupDesc(owner, gpu.BindGroupDesc{
		Label:  p.label + ".blit.bg",
		Layout: p.blitLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Texture: sceneColor},
			{Binding: 1, Sampler: p.nearestSamp},
		},
	})
	if err != nil {
		disposeScope(owner)
		return nil, err
	}
	p.retireBG(p.cachedBlitBG)
	p.cachedBlitScene = sceneColor
	p.cachedBlitBG = outlineCachedBG{bg: bg, owner: owner}
	return bg, nil
}

func (p *SelectionOutlinePass) drawFullscreen(rec RenderPassRecorder, label string, dst *gpu.Texture, pipe *gpu.Pipeline, bg *gpu.BindGroup, dynOff ...uint32) {
	p.att[0] = gpu.ColorAttachment{
		Texture: dst,
		LoadOp:  gpu.LoadClear,
		StoreOp: gpu.StoreStore,
	}
	pass := rec.BeginRenderPass(gpu.RenderPassDesc{
		Label:            label,
		ColorAttachments: p.att[:],
	})
	if pass == nil {
		return
	}
	pass.SetPipeline(pipe)
	pass.SetBindGroup(0, bg, dynOff...)
	pass.Draw(3, 0)
	pass.End()
}

// jfaStartSlot returns the highest power-of-two slot index k in [1, 6] such that
// 2*(2^k) - 1 >= ceil(maxReach), guaranteeing exact Euclidean coverage up to maxReach.
func jfaStartSlot(maxReach float32) int {
	need := int(math.Ceil(float64(maxReach)))
	if need < 2 {
		need = 2
	}
	slot := 1 // step = 2 (reaches up to 3px)
	for slot < outlineJFAStepSlotCount-1 && (2*(1<<uint(slot))-1) < need {
		slot++
	}
	return slot
}

// runJFA executes Jump Flood passes ping-ponging between jfaRT[0] and jfaRT[1]
// starting from seed in jfaRT[0], returning the index (0 or 1) holding the final EDF.
func (p *SelectionOutlinePass) runJFA(rec RenderPassRecorder, opts SelectionOutlineOptions) int {
	maxReach := opts.EdgeThickness + opts.effectiveGlowRadius() + 1.0
	startSlot := jfaStartSlot(maxReach)

	srcIdx := 0
	for slot := startSlot; slot >= 0; slot-- {
		dstIdx := 1 - srcIdx
		p.drawFullscreen(rec, p.label+".jfa", p.jfaRT[dstIdx].Color, p.jfaPipe, p.jfaStepBG[srcIdx], uint32(uint64(slot)*p.align))
		srcIdx = dstIdx
	}
	// JFA+1 refinement pass eliminates rare Voronoi triple-junction artifacts on large radii.
	if startSlot >= 3 {
		dstIdx := 1 - srcIdx
		p.drawFullscreen(rec, p.label+".jfa.refine", p.jfaRT[dstIdx].Color, p.jfaPipe, p.jfaStepBG[srcIdx], 0)
		srcIdx = dstIdx
	}
	return srcIdx
}

func (p *SelectionOutlinePass) prepareFromMask(rec RenderPassRecorder, maskTex, maskDepth, sceneDepth *gpu.Texture, opts SelectionOutlineOptions) error {
	compareDepth := maskDepth != nil && sceneDepth != nil
	seedBG, err := p.ensureSeedBG(maskTex, maskDepth, sceneDepth)
	if err != nil {
		return err
	}
	seedOff := p.writeSeedSlot(opts, compareDepth)
	p.drawFullscreen(rec, p.label+".seed", p.jfaRT[0].Color, p.seedPipe, seedBG, seedOff)
	p.preparedJFA = p.runJFA(rec, opts)
	p.preparedOK = true
	return nil
}

func (p *SelectionOutlinePass) prepareFromObjectID(rec RenderPassRecorder, idTex *gpu.Texture, ids []core.Color, opts SelectionOutlineOptions) error {
	idBG, err := p.ensureIDSeedBG(idTex)
	if err != nil {
		return err
	}
	idOff := p.writeIDSeedSlot(ids, idTex.Desc().Format.IsSRGB())
	p.drawFullscreen(rec, p.label+".id_seed", p.jfaRT[0].Color, p.idSeedPipe, idBG, idOff)
	p.preparedJFA = p.runJFA(rec, opts)
	p.preparedOK = true
	return nil
}

// Prepare computes the Jump Flood Euclidean distance field from the internal mask
// rendered by [SelectionOutlinePass.RenderMask], preparing for [SelectionOutlinePass.Composite].
// Pass any wider EdgeThickness / EdgeGlow overrides here as well as to Composite so
// Jump Flood propagates far enough. When the internal mask is empty, Prepare is a no-op.
func (p *SelectionOutlinePass) Prepare(rec RenderPassRecorder, opts ...SelectionOutlineOptions) error {
	if !p.Valid() {
		return fmt.Errorf("%w: selection outline pass is not valid", ErrInvalidPostProcess)
	}
	if isNilOutlineRecorder(rec) {
		return fmt.Errorf("%w: nil render pass recorder", ErrInvalidPostProcess)
	}
	effOpts, err := p.resolveCallOpts(opts)
	if err != nil {
		return err
	}
	p.checkEpoch()
	if p.maskEmpty || !effOpts.hasVisibleOutput() {
		p.preparedOK = false
		return nil
	}
	pushDebugGroup(rec, p.label+".prepare")
	defer popDebugGroup(rec)
	return p.prepareFromMask(rec, p.maskRT.Color, nil, nil, effOpts)
}

// PrepareWithMask computes the Jump Flood Euclidean distance field from an external
// single-sampled color mask texture (R=selected, G=visible, B=occluded; binary masks
// with R>0.5 and G=B=0 are treated as visible), preparing for [SelectionOutlinePass.Composite].
// Optional sceneDepth is validated when non-nil; to classify visible vs occluded pixels
// by depth comparison, use [SelectionOutlinePass.PrepareWithMaskDepth].
func (p *SelectionOutlinePass) PrepareWithMask(rec RenderPassRecorder, maskTex, sceneDepth *gpu.Texture, opts ...SelectionOutlineOptions) error {
	return p.PrepareWithMaskDepth(rec, maskTex, nil, sceneDepth, opts...)
}

// PrepareWithMaskDepth computes the Jump Flood Euclidean distance field from an
// external single-sampled color mask texture and optional mask/scene depth textures,
// preparing for [SelectionOutlinePass.Composite]. When both maskDepth and sceneDepth
// are non-nil, visible vs occluded classification compares maskDepth against sceneDepth.
func (p *SelectionOutlinePass) PrepareWithMaskDepth(rec RenderPassRecorder, maskTex, maskDepth, sceneDepth *gpu.Texture, opts ...SelectionOutlineOptions) error {
	if !p.Valid() {
		return fmt.Errorf("%w: selection outline pass is not valid", ErrInvalidPostProcess)
	}
	if isNilOutlineRecorder(rec) {
		return fmt.Errorf("%w: nil render pass recorder", ErrInvalidPostProcess)
	}
	effOpts, err := p.resolveCallOpts(opts)
	if err != nil {
		return err
	}
	if err := p.checkColorTex("mask", maskTex); err != nil {
		return err
	}
	if err := p.checkDepthTex("mask depth", maskDepth); err != nil {
		return err
	}
	if err := p.checkDepthTex("scene depth", sceneDepth); err != nil {
		return err
	}
	p.checkEpoch()
	if !effOpts.hasVisibleOutput() {
		p.preparedOK = false
		return nil
	}
	pushDebugGroup(rec, p.label+".prepare")
	defer popDebugGroup(rec)
	return p.prepareFromMask(rec, maskTex, maskDepth, sceneDepth, effOpts)
}

// PrepareWithObjectID extracts a selection mask from an 8-bit RGB object-ID texture
// (linear UNORM or sRGB, such as scenemodel's ShadingObjectID output) matching any
// color in selectedIDs and computes the Jump Flood Euclidean distance field for
// [SelectionOutlinePass.Composite]. Matched object-ID pixels are treated as visible
// (optional sceneDepth is validated when non-nil; use [SelectionOutlinePass.RenderMask]
// for depth-occluded X-ray edges).
func (p *SelectionOutlinePass) PrepareWithObjectID(rec RenderPassRecorder, objectIDTex, sceneDepth *gpu.Texture, selectedIDs []core.Color, opts ...SelectionOutlineOptions) error {
	if !p.Valid() {
		return fmt.Errorf("%w: selection outline pass is not valid", ErrInvalidPostProcess)
	}
	if isNilOutlineRecorder(rec) {
		return fmt.Errorf("%w: nil render pass recorder", ErrInvalidPostProcess)
	}
	effOpts, err := p.resolveCallOpts(opts)
	if err != nil {
		return err
	}
	if len(selectedIDs) > MaxSelectionOutlineIDs {
		return fmt.Errorf("%w: %d selected object IDs exceed MaxSelectionOutlineIDs (%d)", ErrInvalidPostProcess, len(selectedIDs), MaxSelectionOutlineIDs)
	}
	if err := p.checkColorTex("object-ID", objectIDTex); err != nil {
		return err
	}
	if err := p.checkDepthTex("scene depth", sceneDepth); err != nil {
		return err
	}
	p.checkEpoch()
	if len(selectedIDs) == 0 || !effOpts.hasVisibleOutput() {
		p.preparedOK = false
		return nil
	}
	pushDebugGroup(rec, p.label+".prepare_id")
	defer popDebugGroup(rec)
	return p.prepareFromObjectID(rec, objectIDTex, selectedIDs, effOpts)
}

// Composite alpha-blends the prepared outline and optional glow directly into an
// active color-only render pass (with no DepthStencil attachment) targeting
// ColorFormat with SampleCount samples, avoiding an extra full-screen scene color
// copy. Call [SelectionOutlinePass.Prepare] (or one of the PrepareWith* methods,
// passing any larger EdgeThickness/EdgeGlow overrides) before opening pass. If no
// outline is prepared (e.g. empty selection), Composite is a clean no-op.
func (p *SelectionOutlinePass) Composite(pass *gpu.RenderPass, opts ...SelectionOutlineOptions) error {
	return p.compositeWithPipe(pass, p.overlayColorPipe, opts...)
}

// CompositeToOutput is like [SelectionOutlinePass.Composite] but draws into an
// active color-only render pass (with no DepthStencil attachment) targeting
// OutputFormat with SampleCount samples.
func (p *SelectionOutlinePass) CompositeToOutput(pass *gpu.RenderPass, opts ...SelectionOutlineOptions) error {
	pipe := p.overlayOutPipe
	if pipe == nil {
		pipe = p.overlayColorPipe
	}
	return p.compositeWithPipe(pass, pipe, opts...)
}

func (p *SelectionOutlinePass) compositeWithPipe(pass *gpu.RenderPass, pipe *gpu.Pipeline, opts ...SelectionOutlineOptions) error {
	if !p.Valid() {
		return fmt.Errorf("%w: selection outline pass is not valid", ErrInvalidPostProcess)
	}
	if pass == nil {
		return fmt.Errorf("%w: nil render pass", ErrInvalidPostProcess)
	}
	effOpts, err := p.resolveCallOpts(opts)
	if err != nil {
		return err
	}
	if !p.preparedOK || !effOpts.hasVisibleOutput() {
		return nil
	}
	pushPassDebugGroup(pass, p.label+".composite")
	defer popPassDebugGroup(pass)

	compOff := p.writeCompositeSlot(effOpts)
	pass.SetPipeline(pipe)
	pass.SetBindGroup(0, p.overlayBG[p.preparedJFA], compOff)
	pass.Draw(3, 0)
	return nil
}

func (p *SelectionOutlinePass) checkColorTex(name string, tex *gpu.Texture) error {
	if tex == nil || !tex.Valid() {
		return fmt.Errorf("%w: invalid %s texture", ErrInvalidPostProcess, name)
	}
	d := tex.Desc()
	if d.Width != p.width || d.Height != p.height {
		return fmt.Errorf("%w: %s texture is %dx%d, pass is %dx%d", ErrInvalidPostProcess, name, d.Width, d.Height, p.width, p.height)
	}
	if d.Format.IsDepthStencil() {
		return fmt.Errorf("%w: %s texture format %s must be a color format", ErrInvalidPostProcess, name, d.Format)
	}
	if d.SampleCount > 1 {
		return fmt.Errorf("%w: %s texture must be single-sampled (got %d samples)", ErrInvalidPostProcess, name, d.SampleCount)
	}
	return nil
}

func (p *SelectionOutlinePass) checkDepthTex(name string, tex *gpu.Texture) error {
	if tex == nil {
		return nil
	}
	if !tex.Valid() {
		return fmt.Errorf("%w: invalid %s texture", ErrInvalidPostProcess, name)
	}
	d := tex.Desc()
	if d.Width != p.width || d.Height != p.height {
		return fmt.Errorf("%w: %s texture is %dx%d, pass is %dx%d", ErrInvalidPostProcess, name, d.Width, d.Height, p.width, p.height)
	}
	if !d.Format.IsDepth() {
		return fmt.Errorf("%w: %s texture format %s has no depth aspect", ErrInvalidPostProcess, name, d.Format)
	}
	if d.SampleCount > 1 {
		return fmt.Errorf("%w: %s texture must be single-sampled (got %d samples)", ErrInvalidPostProcess, name, d.SampleCount)
	}
	return nil
}

func (p *SelectionOutlinePass) checkApplyTextures(sceneColor, dst *gpu.Texture) (gpu.TextureFormat, error) {
	if err := p.checkColorTex("source color", sceneColor); err != nil {
		return gpu.FormatUndefined, err
	}
	if dst != nil {
		if err := p.checkColorTex("destination", dst); err != nil {
			return gpu.FormatUndefined, err
		}
		if dst == sceneColor {
			return gpu.FormatUndefined, fmt.Errorf("%w: destination texture is also an input", ErrInvalidPostProcess)
		}
	}
	return postDestFormat(dst, p.colorFormat, p.outputFormat)
}

func (p *SelectionOutlinePass) blitPassThrough(rec RenderPassRecorder, sceneColor, dst *gpu.Texture, dstFmt gpu.TextureFormat) error {
	blitBG, err := p.ensureBlitBG(sceneColor)
	if err != nil {
		return err
	}
	pipe := postPickPipeline(dstFmt, p.colorFormat, p.blitColorPipe, p.blitOutPipe)
	p.drawFullscreen(rec, p.label+".passthrough", dst, pipe, blitBG)
	return nil
}

func (p *SelectionOutlinePass) finishApply(rec RenderPassRecorder, sceneColor, dst *gpu.Texture, dstFmt gpu.TextureFormat, opts SelectionOutlineOptions) error {
	compBG, err := p.ensureCompositeBG(sceneColor, p.preparedJFA)
	if err != nil {
		return err
	}
	compOff := p.writeCompositeSlot(opts)
	pipe := postPickPipeline(dstFmt, p.colorFormat, p.compositeColorPipe, p.compositeOutPipe)
	p.drawFullscreen(rec, p.label+".composite", dst, pipe, compBG, compOff)
	return nil
}

// Apply runs the Jump Flood distance field on the internal silhouette mask rendered
// by [SelectionOutlinePass.RenderMask] and composites visible and occluded outlines
// over single-sampled sceneColor into single-sampled dst (or the swapchain when dst
// is nil). When no items were rendered into the mask, Apply copies sceneColor cleanly into dst.
func (p *SelectionOutlinePass) Apply(rec RenderPassRecorder, sceneColor, dst *gpu.Texture, opts ...SelectionOutlineOptions) error {
	if !p.Valid() {
		return fmt.Errorf("%w: selection outline pass is not valid", ErrInvalidPostProcess)
	}
	if isNilOutlineRecorder(rec) {
		return fmt.Errorf("%w: nil render pass recorder", ErrInvalidPostProcess)
	}
	effOpts, err := p.resolveCallOpts(opts)
	if err != nil {
		return err
	}
	dstFmt, err := p.checkApplyTextures(sceneColor, dst)
	if err != nil {
		return err
	}
	p.checkEpoch()

	pushDebugGroup(rec, p.label+".apply")
	defer popDebugGroup(rec)

	if p.maskEmpty || !effOpts.hasVisibleOutput() {
		p.preparedOK = false
		return p.blitPassThrough(rec, sceneColor, dst, dstFmt)
	}
	if err := p.prepareFromMask(rec, p.maskRT.Color, nil, nil, effOpts); err != nil {
		return err
	}
	return p.finishApply(rec, sceneColor, dst, dstFmt, effOpts)
}

// ApplyWithMask consumes an external single-sampled color mask texture (R=selected,
// G=visible, B=occluded; binary single-channel or white masks are treated as visible)
// and composites the outline over sceneColor into dst (or the swapchain when dst is nil).
// Optional sceneDepth is validated when non-nil; to classify visible vs occluded pixels
// by depth comparison, use [SelectionOutlinePass.ApplyWithMaskDepth].
func (p *SelectionOutlinePass) ApplyWithMask(rec RenderPassRecorder, sceneColor, maskTex, sceneDepth, dst *gpu.Texture, opts ...SelectionOutlineOptions) error {
	return p.ApplyWithMaskDepth(rec, sceneColor, maskTex, nil, sceneDepth, dst, opts...)
}

// ApplyWithMaskDepth consumes an external single-sampled color mask texture and
// optional maskDepth/sceneDepth pair (when both depth textures are non-nil, visible
// vs occluded pixels are classified by comparing maskDepth against sceneDepth) and
// composites the outline over sceneColor into dst.
func (p *SelectionOutlinePass) ApplyWithMaskDepth(rec RenderPassRecorder, sceneColor, maskTex, maskDepth, sceneDepth, dst *gpu.Texture, opts ...SelectionOutlineOptions) error {
	if !p.Valid() {
		return fmt.Errorf("%w: selection outline pass is not valid", ErrInvalidPostProcess)
	}
	if isNilOutlineRecorder(rec) {
		return fmt.Errorf("%w: nil render pass recorder", ErrInvalidPostProcess)
	}
	effOpts, err := p.resolveCallOpts(opts)
	if err != nil {
		return err
	}
	dstFmt, err := p.checkApplyTextures(sceneColor, dst)
	if err != nil {
		return err
	}
	if err := p.checkColorTex("mask", maskTex); err != nil {
		return err
	}
	if dst != nil && dst == maskTex {
		return fmt.Errorf("%w: destination texture is also an input", ErrInvalidPostProcess)
	}
	if err := p.checkDepthTex("mask depth", maskDepth); err != nil {
		return err
	}
	if err := p.checkDepthTex("scene depth", sceneDepth); err != nil {
		return err
	}
	p.checkEpoch()

	pushDebugGroup(rec, p.label+".apply_mask")
	defer popDebugGroup(rec)

	if !effOpts.hasVisibleOutput() {
		p.preparedOK = false
		return p.blitPassThrough(rec, sceneColor, dst, dstFmt)
	}
	if err := p.prepareFromMask(rec, maskTex, maskDepth, sceneDepth, effOpts); err != nil {
		return err
	}
	return p.finishApply(rec, sceneColor, dst, dstFmt, effOpts)
}

// ApplyWithObjectID extracts a selection silhouette from an 8-bit RGB object-ID
// texture (linear UNORM or sRGB, such as scenemodel's ShadingObjectID output)
// matching any color in selectedIDs and composites the outline over sceneColor into
// dst. Matched object-ID pixels are treated as visible (optional sceneDepth is
// validated when non-nil; use [SelectionOutlinePass.RenderMask] for depth-occluded
// X-ray edges). When selectedIDs is empty, sceneColor is copied cleanly to dst.
func (p *SelectionOutlinePass) ApplyWithObjectID(rec RenderPassRecorder, sceneColor, objectIDTex, sceneDepth, dst *gpu.Texture, selectedIDs []core.Color, opts ...SelectionOutlineOptions) error {
	if !p.Valid() {
		return fmt.Errorf("%w: selection outline pass is not valid", ErrInvalidPostProcess)
	}
	if isNilOutlineRecorder(rec) {
		return fmt.Errorf("%w: nil render pass recorder", ErrInvalidPostProcess)
	}
	effOpts, err := p.resolveCallOpts(opts)
	if err != nil {
		return err
	}
	if len(selectedIDs) > MaxSelectionOutlineIDs {
		return fmt.Errorf("%w: %d selected object IDs exceed MaxSelectionOutlineIDs (%d)", ErrInvalidPostProcess, len(selectedIDs), MaxSelectionOutlineIDs)
	}
	dstFmt, err := p.checkApplyTextures(sceneColor, dst)
	if err != nil {
		return err
	}
	if err := p.checkColorTex("object-ID", objectIDTex); err != nil {
		return err
	}
	if dst != nil && dst == objectIDTex {
		return fmt.Errorf("%w: destination texture is also an input", ErrInvalidPostProcess)
	}
	if err := p.checkDepthTex("scene depth", sceneDepth); err != nil {
		return err
	}
	p.checkEpoch()

	pushDebugGroup(rec, p.label+".apply_id")
	defer popDebugGroup(rec)

	if len(selectedIDs) == 0 || !effOpts.hasVisibleOutput() {
		p.preparedOK = false
		return p.blitPassThrough(rec, sceneColor, dst, dstFmt)
	}
	if err := p.prepareFromObjectID(rec, objectIDTex, selectedIDs, effOpts); err != nil {
		return err
	}
	return p.finishApply(rec, sceneColor, dst, dstFmt, effOpts)
}

// Close releases all GPU resources owned by p and unregisters them from [Resources].
// It is safe to call on a nil receiver or more than once.
func (p *SelectionOutlinePass) Close() error {
	if p == nil || p.closed {
		return nil
	}
	p.closed = true
	p.preparedOK = false
	p.maskEmpty = true

	p.trackedTargets.release()
	p.trackedBuffers.release()
	if p.maskDrawTrack != 0 {
		untrackGPUResource(p.maskDrawTrack)
		p.maskDrawTrack = 0
	}

	var err error
	err = errors.Join(err, p.flushRetired())
	p.clearExternalBGCaches()
	err = errors.Join(err, p.maskDrawDefaultBG.close())
	for k, entry := range p.alphaDrawBGs {
		err = errors.Join(err, entry.close())
		delete(p.alphaDrawBGs, k)
	}

	err = errors.Join(err, postCloseAll(
		p.jfaStepBG[0], p.jfaStepBG[1],
		p.overlayBG[0], p.overlayBG[1],
		p.jfaStepBuf,
		p.maskRT, p.jfaRT[0], p.jfaRT[1],
		p.maskStaticPipe, p.maskInstancedPipe, p.maskSkinnedPipe,
		p.seedPipe, p.idSeedPipe, p.jfaPipe,
		p.compositeColorPipe, p.compositeOutPipe,
		p.overlayColorPipe, p.overlayOutPipe,
		p.blitColorPipe, p.blitOutPipe,
		p.maskCamLayout, p.maskSkinLayout,
		p.maskSceneLayout, p.maskDrawLayout, p.seedLayout, p.idSeedLayout,
		p.jfaLayout, p.compositeLayout, p.overlayLayout, p.blitLayout,
		p.maskSceneBuf, p.maskDrawBuf, p.seedBuf, p.idSeedBuf, p.compositeBuf,
		p.fallbackWhiteTex, p.fallbackDepthTex,
		p.nearestSamp, p.linearSamp,
	))

	disposeScope(p.maskDrawScope)
	p.maskDrawScope = nil
	disposeScope(p.targetScope)
	p.targetScope = nil
	disposeScope(p.baseScope)
	p.baseScope = nil
	p.maskRT = nil
	p.jfaRT = [2]*gpu.RenderTarget{}
	p.jfaStepBuf = nil
	p.jfaStepBG = [2]*gpu.BindGroup{}
	p.overlayBG = [2]*gpu.BindGroup{}
	p.dev = nil
	return err
}
