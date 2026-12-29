package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// Bind group slots, uniform sizes, and defaults for cel/toon shading (#262).
const (
	// ToonMaterialGroup is the bind group index [ToonWGSL] and [ToonOutlineWGSL] reserve for [GPUToonMaterial] (uniform + base and ramp textures/samplers), alongside [CameraGroup] at group 0. It is the same slot as [MaterialGroup], where the other material pipelines bind their material.
	ToonMaterialGroup = 1
	// ToonSceneGroup is the bind group index [ToonWGSL] and [ToonOutlineWGSL] reserve for the per-draw transform and the key light ([ToonSceneUniform]). Toon shading bands the light of one key light, so it takes that light from a [ToonLight] in this per-draw block rather than binding a whole [LightRig] at [LightGroup].
	ToonSceneGroup = 2
	// ToonSkinGroup is the bind group index of the joint palette ([GPUSkinPalette.BindGroup]) in [ToonSkinnedWGSL] and [ToonSkinnedOutlineWGSL] ([ToonPipelineOptions.SkinLayout]), after [CameraGroup], [ToonMaterialGroup] and [ToonSceneGroup]: the last of the four bind groups WebGPU and WebGL 2 guarantee (#3636).
	ToonSkinGroup = 3

	// ToonUniformSize is the little-endian byte size of the material uniform block [ToonMaterial.AppendUniformData] writes and [ToonWGSL] declares (11 vec4<f32> = 176 bytes).
	ToonUniformSize = 11 * 16
	// ToonSceneUniformSize is the little-endian byte size of the per-draw scene uniform block [ToonSceneUniform.AppendUniformData] writes and [ToonWGSL] declares (2 mat4x4<f32> + 3 vec4<f32> = 176 bytes).
	ToonSceneUniformSize = 2*64 + 3*16

	// DefaultToonBands is the discrete diffuse band count used when [ToonMaterial.Bands] is zero.
	DefaultToonBands = 3
	// MinToonBands is the smallest explicit diffuse band count [ToonMaterial.Validate] accepts.
	MinToonBands = 2
	// MaxToonBands is the largest diffuse band count [ToonMaterial.Validate] accepts.
	MaxToonBands = 8

	// DefaultToonSpecularPower is the Blinn-Phong exponent used when [ToonMaterial.SpecularPower] is zero.
	DefaultToonSpecularPower = 32

	// MaxToonDrawsPerFrame is the most draws [ToonRenderer.Draw] accepts between two calls of [ToonRenderer.Begin] (or two frames), which bounds the scene uniform buffer when a caller that submits with [gpu.Device.Submit] directly forgets to call Begin.
	MaxToonDrawsPerFrame = 1 << 16
)

// ErrInvalidToonMaterial is wrapped by every error [ToonMaterial.Validate], [NewGPUToonMaterial], and [GPUToonMaterial.Update] return for malformed material parameters. Light errors wrap [ErrInvalidLight].
var ErrInvalidToonMaterial = errors.New("render3d: invalid toon material")

// ToonWGSL is the portable cel/toon shading WGSL shader (#262). It uses [CameraWGSL] at @group(0), [GPUToonMaterial] at @group(1), and [ToonSceneUniform] at @group(2), with [MeshVertexLayout] on vertex buffer 0. It uses only standard vertex/fragment stages and arithmetic/pow builtins so it runs identically on WebGPU, Metal, Vulkan, Direct3D 11, OpenGL 3.3, OpenGL ES 3.0, WebGL 2, and NSGo's software renderer.
const ToonWGSL = toonDeclarationsWGSL + toonStaticVertexWGSL + toonFragmentWGSL

// toonDeclarationsWGSL holds [ToonWGSL]'s camera, material and scene bindings, its vertex output and its banding helpers, shared with [ToonSkinnedWGSL].
const toonDeclarationsWGSL = CameraWGSL + `
struct ToonMaterialUniform {
	base_color: vec4<f32>,
	shadow_bands: vec4<f32>,
	spec_color_pow: vec4<f32>,
	thresholds: vec4<f32>,
	rim_outline: vec4<f32>,
	outline_color: vec4<f32>,
	flags: vec4<f32>,
	matcap_gi: vec4<f32>,
	shift_params: vec4<f32>,
	uv_anim: vec4<f32>,
	uniform_gi: vec4<f32>,
}

struct ToonSceneUniform {
	model: mat4x4<f32>,
	normal_mat: mat4x4<f32>,
	to_light: vec4<f32>,
	light_color: vec4<f32>,
	ambient_color: vec4<f32>,
}

@group(1) @binding(0) var<uniform> material: ToonMaterialUniform;
@group(1) @binding(1) var base_tex: texture_2d<f32>;
@group(1) @binding(2) var base_samp: sampler;
@group(1) @binding(3) var ramp_tex: texture_2d<f32>;
@group(1) @binding(4) var ramp_samp: sampler;
@group(1) @binding(5) var shade_tex: texture_2d<f32>;
@group(1) @binding(6) var shade_samp: sampler;
@group(1) @binding(7) var shift_tex: texture_2d<f32>;
@group(1) @binding(8) var shift_samp: sampler;
@group(1) @binding(9) var matcap_tex: texture_2d<f32>;
@group(1) @binding(10) var matcap_samp: sampler;
@group(1) @binding(11) var rim_tex: texture_2d<f32>;
@group(1) @binding(12) var rim_samp: sampler;
@group(1) @binding(13) var uv_mask_tex: texture_2d<f32>;
@group(1) @binding(14) var uv_mask_samp: sampler;

@group(2) @binding(0) var<uniform> scene: ToonSceneUniform;

struct ToonVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world_pos: vec3<f32>,
	@location(1) world_normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

fn toon_smoothstep(edge0: f32, edge1: f32, x: f32) -> f32 {
	let denom = max(edge1 - edge0, 0.00001);
	let t = clamp((x - edge0) / denom, 0.0, 1.0);
	return t * t * (3.0 - 2.0 * t);
}

fn toon_quantize_band(ndl: f32, bands: f32, smoothness: f32) -> f32 {
	let c = clamp(ndl, 0.0, 1.0);
	let n = max(bands, 2.0);
	let x = c * n;
	if (smoothness <= 0.00001) {
		let idx = min(floor(x), n - 1.0);
		return idx / (n - 1.0);
	}
	let w = min(smoothness, 0.5);
	let k = clamp(floor(x + 0.5), 1.0, n - 1.0);
	let t = toon_smoothstep(k - w, k + w, x);
	return (k - 1.0 + t) / (n - 1.0);
}

`

// toonStaticVertexWGSL is [ToonWGSL]'s vertex stage for [MeshVertexLayout] vertices.
const toonStaticVertexWGSL = `
struct ToonVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

@vertex
fn vs_main(in: ToonVertexIn) -> ToonVertexOut {
	var out: ToonVertexOut;
	let world = scene.model * vec4<f32>(in.pos, 1.0);
	out.clip = camera.view_proj * world;
	out.world_pos = world.xyz;
	out.world_normal = (scene.normal_mat * vec4<f32>(in.normal, 0.0)).xyz;
	out.uv = in.uv;
	return out;
}

`

// toonSkinnedVertexWGSL is [ToonSkinnedWGSL]'s vertex stage: it skins each [SkinnedVertexLayout] vertex with the joint palette and then applies the per-draw model and normal matrices, as [LitPBRSkinnedWGSL] does.
const toonSkinnedVertexWGSL = `
@vertex
fn vs_main(in: SkinnedVertexIn) -> ToonVertexOut {
	var out: ToonVertexOut;
	let skinned = skin_position(in.pos, in.joints, in.weights);
	let world = scene.model * vec4<f32>(skinned, 1.0);
	out.clip = camera.view_proj * world;
	out.world_pos = world.xyz;
	out.world_normal = (scene.normal_mat * vec4<f32>(skin_normal(in.normal, in.joints, in.weights), 0.0)).xyz;
	out.uv = in.uv;
	return out;
}

`

// toonFragmentWGSL is the cel-shading fragment stage [ToonWGSL] and [ToonSkinnedWGSL] share.
const toonFragmentWGSL = `@fragment
fn fs_main(in: ToonVertexOut) -> @location(0) vec4<f32> {
	let uv_mask = textureSample(uv_mask_tex, uv_mask_samp, in.uv).b;
	var uv = in.uv;
	let uv_time = material.uv_anim.w;
	if (uv_time != 0.0 && (material.uv_anim.x != 0.0 || material.uv_anim.y != 0.0 || material.uv_anim.z != 0.0)) {
		let t = uv_time * uv_mask;
		let angle = material.uv_anim.z * t;
		if (angle != 0.0) {
			let p = uv - vec2<f32>(0.5, 0.5);
			let ca = cos(angle);
			let sa = sin(angle);
			uv = vec2<f32>(p.x * ca - p.y * sa, p.x * sa + p.y * ca) + vec2<f32>(0.5, 0.5);
		}
		uv = uv + vec2<f32>(material.uv_anim.x * t, material.uv_anim.y * t);
	}

	let texel = textureSample(base_tex, base_samp, uv);
	let shade_sample = textureSample(shade_tex, shade_samp, uv);
	let shift_sample = textureSample(shift_tex, shift_samp, uv);
	let rim_sample = textureSample(rim_tex, rim_samp, uv);
	let albedo = material.base_color * texel;

	let n_len = length(in.world_normal);
	var n = vec3<f32>(0.0, 1.0, 0.0);
	if (n_len > 0.00001) {
		n = in.world_normal / n_len;
	}

	let l_len = length(scene.to_light.xyz);
	var l = vec3<f32>(0.0, 1.0, 0.0);
	if (l_len > 0.00001) {
		l = scene.to_light.xyz / l_len;
	}

	let to_eye = camera.eye.xyz - in.world_pos * camera.eye.w;
	let v_len = length(to_eye);
	var v = vec3<f32>(0.0, 0.0, 1.0);
	if (v_len > 0.00001) {
		v = to_eye / v_len;
	}

	let mtoon_flags = u32(material.flags.w + 0.5);
	var raw_ndl = dot(n, l) + material.shift_params.x;
	if ((mtoon_flags & 1u) != 0u) {
		raw_ndl = raw_ndl + shift_sample.r * material.shift_params.y;
	}
	let ndl = clamp(raw_ndl, 0.0, 1.0);
	let ramp_sample = textureSample(ramp_tex, ramp_samp, vec2<f32>(ndl, 0.5));
	var diffuse_tint: vec3<f32>;
	if (material.flags.x > 0.5) {
		diffuse_tint = ramp_sample.rgb;
	} else {
		let band = toon_quantize_band(ndl, material.shadow_bands.w, material.thresholds.x);
		diffuse_tint = mix(material.shadow_bands.xyz * shade_sample.rgb, vec3<f32>(1.0, 1.0, 1.0), band);
	}

	var amb = scene.ambient_color.xyz;
	let gi_eq = material.matcap_gi.w;
	if (gi_eq > 0.0) {
		var uni_gi = material.uniform_gi.xyz;
		if (material.uniform_gi.w < 0.5) {
			let avg_amb = (amb.x + amb.y + amb.z) * 0.33333334;
			uni_gi = vec3<f32>(avg_amb, avg_amb, avg_amb);
		}
		amb = mix(amb, uni_gi, gi_eq);
	}

	let lit_diffuse = albedo.rgb * (diffuse_tint * scene.light_color.xyz + amb);

	var spec_factor: f32 = 0.0;
	if (ndl > 0.0) {
		let half_sum = l + v;
		let half_len = length(half_sum);
		if (half_len > 0.00001) {
			let h = half_sum / half_len;
			let ndh = max(dot(n, h), 0.0);
			if (ndh > 0.0) {
				let spec_raw = pow(ndh, material.spec_color_pow.w);
				let spec_thresh = material.thresholds.y;
				let spec_smooth = material.thresholds.z;
				if (spec_smooth <= 0.00001) {
					if (spec_raw >= spec_thresh) {
						spec_factor = 1.0;
					}
				} else {
					spec_factor = toon_smoothstep(spec_thresh - spec_smooth, spec_thresh + spec_smooth, spec_raw);
				}
			}
		}
	}
	let lit_spec = material.spec_color_pow.xyz * scene.light_color.xyz * spec_factor;

	let ndv = clamp(dot(n, v), 0.0, 1.0);
	let fresnel = 1.0 - ndv;
	let rim_thresh = material.thresholds.w;
	let rim_smooth = material.flags.z;
	var rim_factor: f32 = 0.0;
	if (rim_smooth <= 0.00001) {
		if (fresnel >= rim_thresh) {
			rim_factor = 1.0;
		}
	} else {
		rim_factor = toon_smoothstep(rim_thresh - rim_smooth, rim_thresh + rim_smooth, fresnel);
	}
	let rim_lighting = mix(vec3<f32>(1.0, 1.0, 1.0), diffuse_tint * scene.light_color.xyz + amb, material.shift_params.z);
	let lit_rim = material.rim_outline.xyz * rim_sample.rgb * rim_factor * rim_lighting;

	let view_n_raw = (camera.view * vec4<f32>(n, 0.0)).xyz;
	let view_n_len = length(view_n_raw);
	var view_n = vec3<f32>(0.0, 0.0, 1.0);
	if (view_n_len > 0.00001) {
		view_n = view_n_raw / view_n_len;
	}
	let matcap_uv = clamp(vec2<f32>(view_n.x * 0.5 + 0.5, 0.5 - view_n.y * 0.5), vec2<f32>(0.0, 0.0), vec2<f32>(1.0, 1.0));
	let matcap_sample = textureSample(matcap_tex, matcap_samp, matcap_uv);
	var lit_matcap = vec3<f32>(0.0, 0.0, 0.0);
	if ((mtoon_flags & 2u) != 0u) {
		lit_matcap = material.matcap_gi.xyz * matcap_sample.rgb;
	}

	let rgb = clamp(lit_diffuse + lit_spec + lit_rim + lit_matcap, vec3<f32>(0.0, 0.0, 0.0), vec3<f32>(1.0, 1.0, 1.0));
	return vec4<f32>(rgb, albedo.a);
}
`

// ToonSkinnedWGSL is [ToonWGSL] for [GPUSkinnedMesh] vertices ([SkinnedVertexLayout]) (#3636): it binds the joint palette ([GPUSkinPalette]) at [ToonSkinGroup] (group 3) after the camera, material and scene groups, skins each position and normal, and then applies [ToonSceneUniform]'s model and normal matrices before the same banded diffuse, ramp, specular and rim shading. [NewToonPipeline] compiles it when [ToonPipelineOptions.SkinLayout] is set.
const ToonSkinnedWGSL = toonDeclarationsWGSL + toonSkinPaletteWGSL + skinnedVertexInWGSL + toonSkinnedVertexWGSL + toonFragmentWGSL

// toonSkinPaletteWGSL declares the joint palette at [ToonSkinGroup] and the skinning helpers.
const toonSkinPaletteWGSL = "\n" + skinPaletteStructWGSL + "@group(3) @binding(0) var<uniform> skin: SkinPalette;\n" + skinFunctionsWGSL

// ToonOutlineWGSL is the inverted-hull outline WGSL shader paired with [ToonWGSL] (#262). Built into a pipeline with [gpu.CullFront] via [NewToonOutlinePipeline], it extrudes each vertex outward along its world-space normal (or projected clip-space normal when [ToonMaterial.OutlineClipSpace] is set) by [ToonMaterial.OutlineWidth] and shades back faces with [ToonMaterial.OutlineColor]. It shares the exact bind group layouts of [ToonWGSL] so the same camera, material, and scene bind groups draw both passes.
const ToonOutlineWGSL = toonOutlineDeclarationsWGSL + "\n" + toonOutlineStaticVertexWGSL + toonOutlineFragmentWGSL

// toonOutlineDeclarationsWGSL holds [ToonOutlineWGSL]'s bindings, its vertex output and the toon_outline_clip extrusion, shared with [ToonSkinnedOutlineWGSL].
const toonOutlineDeclarationsWGSL = CameraWGSL + `
struct ToonMaterialUniform {
	base_color: vec4<f32>,
	shadow_bands: vec4<f32>,
	spec_color_pow: vec4<f32>,
	thresholds: vec4<f32>,
	rim_outline: vec4<f32>,
	outline_color: vec4<f32>,
	flags: vec4<f32>,
	matcap_gi: vec4<f32>,
	shift_params: vec4<f32>,
	uv_anim: vec4<f32>,
	uniform_gi: vec4<f32>,
}

struct ToonSceneUniform {
	model: mat4x4<f32>,
	normal_mat: mat4x4<f32>,
	to_light: vec4<f32>,
	light_color: vec4<f32>,
	ambient_color: vec4<f32>,
}

@group(1) @binding(0) var<uniform> material: ToonMaterialUniform;
@group(2) @binding(0) var<uniform> scene: ToonSceneUniform;

struct ToonOutlineOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) color: vec4<f32>,
}

fn toon_outline_clip(world_pos: vec3<f32>, raw_n: vec3<f32>) -> vec4<f32> {
	let n_len = length(raw_n);
	var world_n = vec3<f32>(0.0, 0.0, 0.0);
	if (n_len > 0.00001) {
		world_n = raw_n / n_len;
	}
	let width = material.rim_outline.w;
	if (material.flags.y > 0.5) {
		let base_clip = camera.view_proj * vec4<f32>(world_pos, 1.0);
		let clip_n = (camera.view_proj * vec4<f32>(world_n, 0.0)).xy;
		// The projection's width-to-height ratio. NDC x spans the viewport's width and y its height, so the offset is made isotropic in pixels by measuring it in units of NDC y.
		var aspect = 1.0;
		if (abs(camera.proj[0][0]) > 0.00001) {
			aspect = abs(camera.proj[1][1] / camera.proj[0][0]);
		}
		let screen_n = vec2<f32>(clip_n.x * aspect, clip_n.y);
		let sn_len = length(screen_n);
		var offset = vec2<f32>(0.0, 0.0);
		if (sn_len > 0.00001) {
			let dir = screen_n / sn_len;
			offset = vec2<f32>(dir.x / aspect, dir.y) * (width * base_clip.w);
		}
		return vec4<f32>(base_clip.xy + offset, base_clip.z, base_clip.w);
	} else {
		let extruded = world_pos + world_n * width;
		return camera.view_proj * vec4<f32>(extruded, 1.0);
	}
}


fn toon_outline_color(raw_n: vec3<f32>) -> vec4<f32> {
	var rgb = material.outline_color.rgb;
	let mix_f = material.shift_params.w;
	if (mix_f > 0.0) {
		let n_len = length(raw_n);
		var n = vec3<f32>(0.0, 1.0, 0.0);
		if (n_len > 0.00001) {
			n = raw_n / n_len;
		}
		let l_len = length(scene.to_light.xyz);
		var l = vec3<f32>(0.0, 1.0, 0.0);
		if (l_len > 0.00001) {
			l = scene.to_light.xyz / l_len;
		}
		let lighting = scene.light_color.xyz * clamp(dot(n, l), 0.0, 1.0) + scene.ambient_color.xyz;
		rgb = rgb * mix(vec3<f32>(1.0, 1.0, 1.0), lighting, mix_f);
	}
	return vec4<f32>(rgb, material.outline_color.a);
}


`

// toonOutlineStaticVertexWGSL is [ToonOutlineWGSL]'s vertex stage for [MeshVertexLayout] vertices.
const toonOutlineStaticVertexWGSL = `struct ToonOutlineIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

@vertex
fn vs_outline(in: ToonOutlineIn) -> ToonOutlineOut {
	var out: ToonOutlineOut;
	let world_pos = (scene.model * vec4<f32>(in.pos, 1.0)).xyz;
	let raw_n = (scene.normal_mat * vec4<f32>(in.normal, 0.0)).xyz;
	out.clip = toon_outline_clip(world_pos, raw_n);
	out.color = toon_outline_color(raw_n);
	return out;
}

`

// toonOutlineSkinnedVertexWGSL is [ToonSkinnedOutlineWGSL]'s vertex stage: it skins the position and normal, applies the per-draw model and normal matrices, and extrudes like [ToonOutlineWGSL].
const toonOutlineSkinnedVertexWGSL = `
@vertex
fn vs_outline(in: SkinnedVertexIn) -> ToonOutlineOut {
	var out: ToonOutlineOut;
	let skinned = skin_position(in.pos, in.joints, in.weights);
	let world_pos = (scene.model * vec4<f32>(skinned, 1.0)).xyz;
	let raw_n = (scene.normal_mat * vec4<f32>(skin_normal(in.normal, in.joints, in.weights), 0.0)).xyz;
	out.clip = toon_outline_clip(world_pos, raw_n);
	out.color = toon_outline_color(raw_n);
	return out;
}

`

// toonOutlineFragmentWGSL is the flat outline color fragment stage both outline shaders share.
const toonOutlineFragmentWGSL = `@fragment
fn fs_outline(in: ToonOutlineOut) -> @location(0) vec4<f32> {
	return in.color;
}
`

// ToonSkinnedOutlineWGSL is [ToonOutlineWGSL] for [GPUSkinnedMesh] vertices ([SkinnedVertexLayout]) (#3636): it binds the joint palette at [ToonSkinGroup] (group 3), skins each position and normal, applies [ToonSceneUniform]'s model and normal matrices, and then extrudes the hull along the skinned normal in world or clip space exactly as [ToonOutlineWGSL] does, so the outline follows the pose. [NewToonOutlinePipeline] compiles it when [ToonPipelineOptions.SkinLayout] is set.
const ToonSkinnedOutlineWGSL = toonOutlineDeclarationsWGSL + toonSkinPaletteWGSL + skinnedVertexInWGSL + toonOutlineSkinnedVertexWGSL + toonOutlineFragmentWGSL

// ToonMaterial defines cel/toon shading parameters: banded diffuse lighting (or a 1D ramp texture), hard stepped specular highlights, Fresnel rim lighting, and inverted-hull outline styling (#262).
type ToonMaterial struct {
	// BaseColorFactor is the linear RGBA base surface color multiplier, as in [Material]. Its alpha is written to the output alpha, which only a pipeline built with [NewToonPipeline] and a [ToonPipelineOptions.Blend] blends with: [ToonRenderer] draws opaque.
	BaseColorFactor [4]float32
	// BaseColorTexture is an optional 2D albedo texture multiplied with BaseColorFactor. When nil, [MaterialDefaults.WhiteSRGB] is bound.
	BaseColorTexture *GPUTexture
	// BaseColorSampler is the sampler for BaseColorTexture. When nil, [MaterialDefaults.Sampler] (linear repeat) is bound.
	BaseColorSampler *GPUSampler

	// ShadowColor is the linear RGB tint applied to the darkest diffuse band.
	ShadowColor [3]float32
	// Bands is the number of discrete diffuse cel-shading bands in [MinToonBands, MaxToonBands] (2..8). Zero defaults to [DefaultToonBands] (3). Ignored when RampTexture is set.
	Bands int
	// BandSmoothness controls transition softness between diffuse bands in [0, 0.5]. Zero produces crisp hard cel steps; small positive values anti-alias band boundaries.
	BandSmoothness float32

	// RampTexture is an optional 1D horizontal cel-ramp texture (height >= 1) sampled at u = clamp(N·L, 0, 1). When non-nil, its RGB value replaces analytical band quantization.
	RampTexture *GPUTexture
	// RampSampler is the sampler for RampTexture. When nil and RampTexture is set, the material creates a linear-clamp sampler so the ramp's ends do not wrap into each other.
	RampSampler *GPUSampler

	// SpecularColor is the linear RGB color of the stepped cel specular highlight. Zero disables specular highlights.
	SpecularColor [3]float32
	// SpecularPower is the Blinn-Phong shininess exponent. Zero defaults to [DefaultToonSpecularPower] (32).
	SpecularPower float32
	// SpecularThreshold is the step cutoff in [0, 1] applied to pow(N·H, SpecularPower).
	SpecularThreshold float32
	// SpecularSmoothness controls specular edge softness in [0, 0.5]. Zero gives a hard cel highlight edge.
	SpecularSmoothness float32

	// RimColor is the linear RGB color of the Fresnel rim highlight. Zero disables rim highlights.
	RimColor [3]float32
	// RimThreshold is the Fresnel cutoff in [0, 1] applied to (1 - N·V); higher values produce a thinner silhouette rim.
	RimThreshold float32
	// RimSmoothness controls rim edge softness in [0, 0.5]. Zero gives a crisp rim step.
	RimSmoothness float32

	// OutlineColor is the linear RGBA color of the inverted-hull outline pass. An alpha of 0 turns the outline off; other alpha values only blend in a pipeline built with [NewToonOutlinePipeline] and a [ToonPipelineOptions.Blend], since [ToonRenderer] draws opaque.
	OutlineColor [4]float32
	// OutlineWidth is the normal-extrusion distance of the inverted-hull outline pass: in world units, or with OutlineClipSpace in NDC y units, so the outline is OutlineWidth × viewport height / 2 pixels thick. Zero disables the outline pass.
	OutlineWidth float32
	// OutlineClipSpace extrudes outline vertices along their projected normal on screen instead of in world space, giving the same thickness in pixels at every distance and in every direction. It reads the aspect ratio from the camera's projection, which must match the viewport's.
	OutlineClipSpace bool

	// ShadeMultiplyTexture is an optional sRGB texture modulating ShadowColor in the darkest band (MToon shadeMultiplyTexture). Nil binds white.
	ShadeMultiplyTexture *GPUTexture
	// ShadeMultiplySampler is the sampler for ShadeMultiplyTexture. Nil binds [MaterialDefaults.Sampler].
	ShadeMultiplySampler *GPUSampler

	// ShadingShift offsets N·L before cel quantization or ramp sampling (MToon shadingShiftFactor).
	ShadingShift float32
	// ShadingShiftTexture is an optional linear texture whose red channel scaled by ShadingShiftTextureScale adds to ShadingShift (MToon shadingShiftTexture).
	ShadingShiftTexture *GPUTexture
	// ShadingShiftSampler is the sampler for ShadingShiftTexture. Nil binds [MaterialDefaults.Sampler].
	ShadingShiftSampler *GPUSampler
	// ShadingShiftTextureScale scales ShadingShiftTexture.r when ShadingShiftTexture is non-nil.
	ShadingShiftTextureScale float32

	// MatcapFactor is the linear RGB multiplier for MatcapTexture (MToon matcapFactor).
	MatcapFactor [3]float32
	// MatcapTexture is an optional sRGB spherical environment texture sampled by view-space normal (MToon matcapTexture).
	MatcapTexture *GPUTexture
	// MatcapSampler is the sampler for MatcapTexture. Nil binds [MaterialDefaults.Sampler].
	MatcapSampler *GPUSampler

	// RimMultiplyTexture is an optional sRGB texture modulating RimColor (MToon rimMultiplyTexture). Nil binds white.
	RimMultiplyTexture *GPUTexture
	// RimMultiplySampler is the sampler for RimMultiplyTexture. Nil binds [MaterialDefaults.Sampler].
	RimMultiplySampler *GPUSampler
	// RimLightingMixFactor in [0, 1] blends rim lighting between unlit (0, default) and scene lighting (1, MToon rimLightingMixFactor).
	RimLightingMixFactor float32
	// OutlineLightingMixFactor in [0, 1] blends outline color between unlit (0, default) and scene lighting (1, MToon outlineLightingMixFactor).
	OutlineLightingMixFactor float32

	// GIEqualizationFactor in [0, 1] interpolates directional ambient toward UniformGI (or scalar average ambient when UniformGI is zero). Zero keeps directional ambient unchanged.
	GIEqualizationFactor float32
	// UniformGI is an optional linear RGB uniform GI color mixed with ambient by GIEqualizationFactor.
	UniformGI [3]float32

	// RenderQueueOffset adjusts draw order in [ToonRenderer] batches (lower offsets draw first, matching MToon renderQueueOffsetNumber in [-9, 9]).
	RenderQueueOffset int

	// UVAnimationMaskTexture is an optional linear texture whose blue channel modulates UV animation speed (MToon uvAnimationMaskTexture). Nil binds white (mask = 1).
	UVAnimationMaskTexture *GPUTexture
	// UVAnimationMaskSampler is the sampler for UVAnimationMaskTexture. Nil binds [MaterialDefaults.Sampler].
	UVAnimationMaskSampler *GPUSampler
	// UVAnimationScrollX is UV scroll speed along U in UV units per second.
	UVAnimationScrollX float32
	// UVAnimationScrollY is UV scroll speed along V in UV units per second.
	UVAnimationScrollY float32
	// UVAnimationRotation is UV rotation speed around (0.5, 0.5) in radians per second.
	UVAnimationRotation float32
	// UVAnimationTime is the elapsed UV animation time in seconds.
	UVAnimationTime float32
}

// DefaultToonMaterial returns a ready-to-use cel-shaded material with 3 crisp bands, a cool shadow tint, subtle specular and rim highlights, and a dark silhouette outline.
func DefaultToonMaterial() ToonMaterial {
	return ToonMaterial{
		BaseColorFactor:    [4]float32{1, 1, 1, 1},
		ShadowColor:        [3]float32{0.25, 0.28, 0.38},
		Bands:              DefaultToonBands,
		BandSmoothness:     0,
		SpecularColor:      [3]float32{0.85, 0.85, 0.85},
		SpecularPower:      DefaultToonSpecularPower,
		SpecularThreshold:  0.5,
		SpecularSmoothness: 0.02,
		RimColor:           [3]float32{0.6, 0.75, 0.9},
		RimThreshold:       0.65,
		RimSmoothness:      0.04,
		OutlineColor:       [4]float32{0.05, 0.05, 0.08, 1},
		OutlineWidth:       0.035,
	}
}

// EffectiveBands returns m.Bands, or [DefaultToonBands] when m.Bands is zero.
func (m ToonMaterial) EffectiveBands() int {
	if m.Bands == 0 {
		return DefaultToonBands
	}
	return m.Bands
}

// EffectiveSpecularPower returns m.SpecularPower, or [DefaultToonSpecularPower] when m.SpecularPower is zero.
func (m ToonMaterial) EffectiveSpecularPower() float32 {
	if m.SpecularPower == 0 {
		return DefaultToonSpecularPower
	}
	return m.SpecularPower
}

// HasOutline reports whether m draws an inverted-hull outline (positive width and non-zero outline alpha).
func (m ToonMaterial) HasOutline() bool {
	return m.OutlineWidth > 0 && m.OutlineColor[3] > 0
}

// Validate checks every scalar, color, band count, threshold, and optional GPU handle on m. Every error wraps [ErrInvalidToonMaterial].
func (m ToonMaterial) Validate() error {
	for i, c := range m.BaseColorFactor[:3] {
		if !finite(c) || c < 0 {
			return fmt.Errorf("%w: BaseColorFactor[%d] = %v must be finite and >= 0", ErrInvalidToonMaterial, i, c)
		}
	}
	if !finite(m.BaseColorFactor[3]) || m.BaseColorFactor[3] < 0 || m.BaseColorFactor[3] > 1 {
		return fmt.Errorf("%w: BaseColorFactor alpha %v must be in [0, 1]", ErrInvalidToonMaterial, m.BaseColorFactor[3])
	}
	for i, c := range m.ShadowColor {
		if !finite(c) || c < 0 {
			return fmt.Errorf("%w: ShadowColor[%d] = %v must be finite and >= 0", ErrInvalidToonMaterial, i, c)
		}
	}
	if m.Bands != 0 && (m.Bands < MinToonBands || m.Bands > MaxToonBands) {
		return fmt.Errorf("%w: Bands %d must be 0 (default %d) or in [%d, %d]", ErrInvalidToonMaterial, m.Bands, DefaultToonBands, MinToonBands, MaxToonBands)
	}
	if !finite(m.BandSmoothness) || m.BandSmoothness < 0 || m.BandSmoothness > 0.5 {
		return fmt.Errorf("%w: BandSmoothness %v must be in [0, 0.5]", ErrInvalidToonMaterial, m.BandSmoothness)
	}
	for i, c := range m.SpecularColor {
		if !finite(c) || c < 0 {
			return fmt.Errorf("%w: SpecularColor[%d] = %v must be finite and >= 0", ErrInvalidToonMaterial, i, c)
		}
	}
	if !finite(m.SpecularPower) || m.SpecularPower < 0 {
		return fmt.Errorf("%w: SpecularPower %v must be finite and >= 0", ErrInvalidToonMaterial, m.SpecularPower)
	}
	if !finite(m.SpecularThreshold) || m.SpecularThreshold < 0 || m.SpecularThreshold > 1 {
		return fmt.Errorf("%w: SpecularThreshold %v must be in [0, 1]", ErrInvalidToonMaterial, m.SpecularThreshold)
	}
	if !finite(m.SpecularSmoothness) || m.SpecularSmoothness < 0 || m.SpecularSmoothness > 0.5 {
		return fmt.Errorf("%w: SpecularSmoothness %v must be in [0, 0.5]", ErrInvalidToonMaterial, m.SpecularSmoothness)
	}
	for i, c := range m.RimColor {
		if !finite(c) || c < 0 {
			return fmt.Errorf("%w: RimColor[%d] = %v must be finite and >= 0", ErrInvalidToonMaterial, i, c)
		}
	}
	if !finite(m.RimThreshold) || m.RimThreshold < 0 || m.RimThreshold > 1 {
		return fmt.Errorf("%w: RimThreshold %v must be in [0, 1]", ErrInvalidToonMaterial, m.RimThreshold)
	}
	if !finite(m.RimSmoothness) || m.RimSmoothness < 0 || m.RimSmoothness > 0.5 {
		return fmt.Errorf("%w: RimSmoothness %v must be in [0, 0.5]", ErrInvalidToonMaterial, m.RimSmoothness)
	}
	for i, c := range m.OutlineColor[:3] {
		if !finite(c) || c < 0 {
			return fmt.Errorf("%w: OutlineColor[%d] = %v must be finite and >= 0", ErrInvalidToonMaterial, i, c)
		}
	}
	if !finite(m.OutlineColor[3]) || m.OutlineColor[3] < 0 || m.OutlineColor[3] > 1 {
		return fmt.Errorf("%w: OutlineColor alpha %v must be in [0, 1]", ErrInvalidToonMaterial, m.OutlineColor[3])
	}
	if !finite(m.OutlineWidth) || m.OutlineWidth < 0 {
		return fmt.Errorf("%w: OutlineWidth %v must be finite and >= 0", ErrInvalidToonMaterial, m.OutlineWidth)
	}
	if m.BaseColorTexture != nil && !m.BaseColorTexture.Valid() {
		return fmt.Errorf("%w: BaseColorTexture is not valid", ErrInvalidToonMaterial)
	}
	if m.BaseColorSampler != nil && !m.BaseColorSampler.Valid() {
		return fmt.Errorf("%w: BaseColorSampler is not valid", ErrInvalidToonMaterial)
	}
	if m.RampTexture != nil && !m.RampTexture.Valid() {
		return fmt.Errorf("%w: RampTexture is not valid", ErrInvalidToonMaterial)
	}
	if m.RampSampler != nil && !m.RampSampler.Valid() {
		return fmt.Errorf("%w: RampSampler is not valid", ErrInvalidToonMaterial)
	}
	if m.ShadeMultiplyTexture != nil && !m.ShadeMultiplyTexture.Valid() {
		return fmt.Errorf("%w: ShadeMultiplyTexture is not valid", ErrInvalidToonMaterial)
	}
	if m.ShadeMultiplySampler != nil && !m.ShadeMultiplySampler.Valid() {
		return fmt.Errorf("%w: ShadeMultiplySampler is not valid", ErrInvalidToonMaterial)
	}
	if !finite(m.ShadingShift) {
		return fmt.Errorf("%w: ShadingShift %v must be finite", ErrInvalidToonMaterial, m.ShadingShift)
	}
	if !finite(m.ShadingShiftTextureScale) {
		return fmt.Errorf("%w: ShadingShiftTextureScale %v must be finite", ErrInvalidToonMaterial, m.ShadingShiftTextureScale)
	}
	if m.ShadingShiftTexture != nil && !m.ShadingShiftTexture.Valid() {
		return fmt.Errorf("%w: ShadingShiftTexture is not valid", ErrInvalidToonMaterial)
	}
	if m.ShadingShiftSampler != nil && !m.ShadingShiftSampler.Valid() {
		return fmt.Errorf("%w: ShadingShiftSampler is not valid", ErrInvalidToonMaterial)
	}
	for i, c := range m.MatcapFactor {
		if !finite(c) || c < 0 {
			return fmt.Errorf("%w: MatcapFactor[%d] = %v must be finite and >= 0", ErrInvalidToonMaterial, i, c)
		}
	}
	if m.MatcapTexture != nil && !m.MatcapTexture.Valid() {
		return fmt.Errorf("%w: MatcapTexture is not valid", ErrInvalidToonMaterial)
	}
	if m.MatcapSampler != nil && !m.MatcapSampler.Valid() {
		return fmt.Errorf("%w: MatcapSampler is not valid", ErrInvalidToonMaterial)
	}
	if m.RimMultiplyTexture != nil && !m.RimMultiplyTexture.Valid() {
		return fmt.Errorf("%w: RimMultiplyTexture is not valid", ErrInvalidToonMaterial)
	}
	if !finite(m.RimLightingMixFactor) || m.RimLightingMixFactor < 0 || m.RimLightingMixFactor > 1 {
		return fmt.Errorf("%w: RimLightingMixFactor %v must be in [0, 1]", ErrInvalidToonMaterial, m.RimLightingMixFactor)
	}
	if !finite(m.OutlineLightingMixFactor) || m.OutlineLightingMixFactor < 0 || m.OutlineLightingMixFactor > 1 {
		return fmt.Errorf("%w: OutlineLightingMixFactor %v must be in [0, 1]", ErrInvalidToonMaterial, m.OutlineLightingMixFactor)
	}
	if m.RimMultiplySampler != nil && !m.RimMultiplySampler.Valid() {
		return fmt.Errorf("%w: RimMultiplySampler is not valid", ErrInvalidToonMaterial)
	}
	if !finite(m.GIEqualizationFactor) || m.GIEqualizationFactor < 0 || m.GIEqualizationFactor > 1 {
		return fmt.Errorf("%w: GIEqualizationFactor %v must be in [0, 1]", ErrInvalidToonMaterial, m.GIEqualizationFactor)
	}
	for i, c := range m.UniformGI {
		if !finite(c) || c < 0 {
			return fmt.Errorf("%w: UniformGI[%d] = %v must be finite and >= 0", ErrInvalidToonMaterial, i, c)
		}
	}
	if m.UVAnimationMaskTexture != nil && !m.UVAnimationMaskTexture.Valid() {
		return fmt.Errorf("%w: UVAnimationMaskTexture is not valid", ErrInvalidToonMaterial)
	}
	if m.UVAnimationMaskSampler != nil && !m.UVAnimationMaskSampler.Valid() {
		return fmt.Errorf("%w: UVAnimationMaskSampler is not valid", ErrInvalidToonMaterial)
	}
	if !finite(m.UVAnimationScrollX) || !finite(m.UVAnimationScrollY) || !finite(m.UVAnimationRotation) || !finite(m.UVAnimationTime) {
		return fmt.Errorf("%w: UV animation parameters must be finite", ErrInvalidToonMaterial)
	}
	return nil
}

// AppendUniformData appends m's [ToonUniformSize]-byte little-endian uniform block matching [ToonWGSL] and [ToonOutlineWGSL] to dst and returns the extended slice. It allocates only when dst lacks capacity for [ToonUniformSize] more bytes.
func (m ToonMaterial) AppendUniformData(dst []byte) []byte {
	start := len(dst)
	dst = grow(dst, ToonUniformSize)
	out := dst[start:]

	useRamp := float32(0)
	if m.RampTexture != nil {
		useRamp = 1
	}
	clipSpace := float32(0)
	if m.OutlineClipSpace {
		clipSpace = 1
	}

	mtoonFlags := uint32(0)
	if m.ShadingShiftTexture != nil {
		mtoonFlags |= 1
	}
	if m.MatcapTexture != nil {
		mtoonFlags |= 2
	}
	hasUniformGI := float32(0)
	if m.UniformGI[0] > 0 || m.UniformGI[1] > 0 || m.UniformGI[2] > 0 {
		hasUniformGI = 1
	}

	vals := [44]float32{
		// base_color
		m.BaseColorFactor[0], m.BaseColorFactor[1], m.BaseColorFactor[2], m.BaseColorFactor[3],
		// shadow_bands
		m.ShadowColor[0], m.ShadowColor[1], m.ShadowColor[2], float32(m.EffectiveBands()),
		// spec_color_pow
		m.SpecularColor[0], m.SpecularColor[1], m.SpecularColor[2], m.EffectiveSpecularPower(),
		// thresholds
		m.BandSmoothness, m.SpecularThreshold, m.SpecularSmoothness, m.RimThreshold,
		// rim_outline
		m.RimColor[0], m.RimColor[1], m.RimColor[2], m.OutlineWidth,
		// outline_color
		m.OutlineColor[0], m.OutlineColor[1], m.OutlineColor[2], m.OutlineColor[3],
		// flags
		useRamp, clipSpace, m.RimSmoothness, float32(mtoonFlags),
		// matcap_gi
		m.MatcapFactor[0], m.MatcapFactor[1], m.MatcapFactor[2], m.GIEqualizationFactor,
		// shift_params
		m.ShadingShift, m.ShadingShiftTextureScale, m.RimLightingMixFactor, m.OutlineLightingMixFactor,
		// uv_anim
		m.UVAnimationScrollX, m.UVAnimationScrollY, m.UVAnimationRotation, m.UVAnimationTime,
		// uniform_gi
		m.UniformGI[0], m.UniformGI[1], m.UniformGI[2], hasUniformGI,
	}
	for i, v := range vals {
		binary.LittleEndian.PutUint32(out[i*4:], math.Float32bits(v))
	}
	return dst
}

// ToonLight is the light a toon-shaded draw receives: one directional key light, whose N·L is quantized into bands, plus an ambient fill added to every band. Both use the same types and conventions as a [LightRig]: Key.Direction is the direction the light's rays travel, and an Intensity of 0 turns a light off.
type ToonLight struct {
	Key     DirectionalLight
	Ambient AmbientLight
}

// DefaultToonLight returns a white key light shining down from the upper front right with a dim cool ambient fill.
func DefaultToonLight() ToonLight {
	return ToonLight{
		Key: DirectionalLight{
			Direction: math3d.Vec3{X: -0.45, Y: -0.8, Z: -0.4}.Norm(),
			Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity: 1,
		},
		Ambient: AmbientLight{Color: math3d.Vec3{X: 0.05, Y: 0.06, Z: 0.08}, Intensity: 1},
	}
}

// ToonLightFromRig returns the toon light for a scene lit by rig: its first directional light as the key light and its ambient fill. Point lights and further directional lights are not used. It returns an error wrapping [ErrInvalidLight] when rig is invalid or has no directional light.
func ToonLightFromRig(rig LightRig) (ToonLight, error) {
	if err := rig.Validate(); err != nil {
		return ToonLight{}, err
	}
	if len(rig.Directional) == 0 {
		return ToonLight{}, fmt.Errorf("%w: toon shading needs a directional key light", ErrInvalidLight)
	}
	return ToonLight{Key: rig.Directional[0], Ambient: rig.Ambient}, nil
}

// Validate reports whether the key light has a finite non-zero direction and both lights have finite non-negative colors and intensities. Every error wraps [ErrInvalidLight].
func (l ToonLight) Validate() error {
	if err := l.Key.Validate(); err != nil {
		return fmt.Errorf("toon key light: %w", err)
	}
	if err := l.Ambient.Validate(); err != nil {
		return fmt.Errorf("toon ambient light: %w", err)
	}
	return nil
}

// resolved returns the unit vector toward the key light and the key and ambient radiance. A degenerate key direction yields zero key radiance, as [LightRig.AppendUniformData] does.
func (l ToonLight) resolved() (toLight, color, ambient math3d.Vec3) {
	ambient = l.Ambient.Color.Scale(l.Ambient.Intensity)
	d, ok := toonNormalizeVec3(l.Key.Direction)
	if !ok {
		return math3d.Vec3{}, math3d.Vec3{}, ambient
	}
	return d.Scale(-1), l.Key.Color.Scale(l.Key.Intensity), ambient
}

// ToonSceneUniform holds the per-draw model matrix, inverse-transpose normal matrix, and key and ambient light packed for @group(2) in [ToonWGSL] and [ToonOutlineWGSL].
type ToonSceneUniform struct {
	Model        math3d.Mat4
	NormalMatrix math3d.Mat4
	// ToLight is the unit vector from a surface toward the key light (the opposite of [DirectionalLight.Direction]).
	ToLight math3d.Vec3
	// LightColor is the key light's linear radiance (Color × Intensity).
	LightColor math3d.Vec3
	// AmbientColor is the ambient fill's linear radiance (Color × Intensity).
	AmbientColor math3d.Vec3
}

// NewToonSceneUniform builds a [ToonSceneUniform] from a world transform (zero value means identity) and a [ToonLight].
func NewToonSceneUniform(model math3d.Mat4, light ToonLight) ToonSceneUniform {
	if model == (math3d.Mat4{}) {
		model = math3d.Mat4Identity()
	}
	toLight, col, amb := light.resolved()
	return ToonSceneUniform{
		Model:        model,
		NormalMatrix: toonNormalMatrix(model),
		ToLight:      toLight,
		LightColor:   col,
		AmbientColor: amb,
	}
}

// AppendUniformData appends u's [ToonSceneUniformSize]-byte little-endian uniform block matching [ToonWGSL] and [ToonOutlineWGSL] to dst. It allocates only when dst lacks capacity for [ToonSceneUniformSize] more bytes.
func (u ToonSceneUniform) AppendUniformData(dst []byte) []byte {
	start := len(dst)
	dst = grow(dst, ToonSceneUniformSize)
	out := dst[start : start+ToonSceneUniformSize]
	_ = out[ToonSceneUniformSize-1]
	putMat4(out[0:64], &u.Model)
	putMat4(out[64:128], &u.NormalMatrix)
	binary.LittleEndian.PutUint32(out[128:132], math.Float32bits(u.ToLight.X))
	binary.LittleEndian.PutUint32(out[132:136], math.Float32bits(u.ToLight.Y))
	binary.LittleEndian.PutUint32(out[136:140], math.Float32bits(u.ToLight.Z))
	binary.LittleEndian.PutUint32(out[140:144], 0)
	binary.LittleEndian.PutUint32(out[144:148], math.Float32bits(u.LightColor.X))
	binary.LittleEndian.PutUint32(out[148:152], math.Float32bits(u.LightColor.Y))
	binary.LittleEndian.PutUint32(out[152:156], math.Float32bits(u.LightColor.Z))
	binary.LittleEndian.PutUint32(out[156:160], 0)
	binary.LittleEndian.PutUint32(out[160:164], math.Float32bits(u.AmbientColor.X))
	binary.LittleEndian.PutUint32(out[164:168], math.Float32bits(u.AmbientColor.Y))
	binary.LittleEndian.PutUint32(out[168:172], math.Float32bits(u.AmbientColor.Z))
	binary.LittleEndian.PutUint32(out[172:176], 0)
	return dst
}

// ToonQuantizeBand evaluates the discrete cel-shading band factor in [0, 1] for ndl = N·L, matching [ToonWGSL]'s toon_quantize_band function. Bands < [MinToonBands] default to [DefaultToonBands]. Smoothness 0 produces hard steps; values in (0, 0.5] anti-alias each band boundary smoothly.
func ToonQuantizeBand(ndl float32, bands int, smoothness float32) float32 {
	if bands < MinToonBands {
		bands = DefaultToonBands
	}
	c := clamp01(ndl)
	n := float32(bands)
	x := c * n
	if smoothness <= 1e-5 {
		idx := float32(math.Floor(float64(x)))
		if idx > n-1 {
			idx = n - 1
		}
		return idx / (n - 1)
	}
	w := smoothness
	if w > 0.5 {
		w = 0.5
	}
	k := float32(math.Floor(float64(x + 0.5)))
	if k < 1 {
		k = 1
	}
	if k > n-1 {
		k = n - 1
	}
	t := toonSmoothstep(k-w, k+w, x)
	return (k - 1 + t) / (n - 1)
}

// ToonEvalInput supplies the surface normal, the directions toward the key light and the viewer, the light radiance, and optional texture samples for [EvaluateToon].
type ToonEvalInput struct {
	Normal math3d.Vec3
	// ToLight points from the surface toward the key light, like [ToonSceneUniform.ToLight].
	ToLight      math3d.Vec3
	ViewDir      math3d.Vec3
	LightColor   math3d.Vec3
	AmbientColor math3d.Vec3
	// BaseSample is an optional linear RGBA sample from BaseColorTexture. Nil means opaque white {1, 1, 1, 1}.
	BaseSample *[4]float32
	// RampSample is an optional linear RGB sample from RampTexture. When non-nil, it replaces analytical band quantization.
	RampSample *[3]float32
	// ShadeSample is an optional linear RGB sample from ShadeMultiplyTexture. Nil means white {1, 1, 1}.
	ShadeSample *[3]float32
	// ShadingShiftSample is an optional linear R channel sample from ShadingShiftTexture.
	ShadingShiftSample *float32
	// MatcapSample is an optional linear RGB sample from MatcapTexture.
	MatcapSample *[3]float32
	// RimSample is an optional linear RGB sample from RimMultiplyTexture. Nil means white {1, 1, 1}.
	RimSample *[3]float32
}

// EvaluateToon is the pure-Go CPU reference implementation of [ToonWGSL] for deterministic unit testing and golden-render parity checks. It returns linear RGBA with RGB clamped to [0, 1].
func EvaluateToon(mat ToonMaterial, in ToonEvalInput) [4]float32 {
	tex := [4]float32{1, 1, 1, 1}
	if in.BaseSample != nil {
		tex = *in.BaseSample
	}
	albedo := [4]float32{
		mat.BaseColorFactor[0] * tex[0],
		mat.BaseColorFactor[1] * tex[1],
		mat.BaseColorFactor[2] * tex[2],
		mat.BaseColorFactor[3] * tex[3],
	}

	n, ok := toonNormalizeVec3(in.Normal)
	if !ok {
		n = math3d.Vec3{Y: 1}
	}
	l, ok := toonNormalizeVec3(in.ToLight)
	if !ok {
		l = math3d.Vec3{Y: 1}
	}
	v, ok := toonNormalizeVec3(in.ViewDir)
	if !ok {
		v = math3d.Vec3{Z: 1}
	}

	rawNDL := n.Dot(l) + mat.ShadingShift
	if in.ShadingShiftSample != nil {
		rawNDL += *in.ShadingShiftSample * mat.ShadingShiftTextureScale
	}
	ndl := clamp01(rawNDL)
	shadeTex := [3]float32{1, 1, 1}
	if in.ShadeSample != nil {
		shadeTex = *in.ShadeSample
	}
	var diffuseTint [3]float32
	if in.RampSample != nil {
		diffuseTint = *in.RampSample
	} else {
		band := ToonQuantizeBand(ndl, mat.EffectiveBands(), mat.BandSmoothness)
		diffuseTint = [3]float32{
			mat.ShadowColor[0]*shadeTex[0] + (1-mat.ShadowColor[0]*shadeTex[0])*band,
			mat.ShadowColor[1]*shadeTex[1] + (1-mat.ShadowColor[1]*shadeTex[1])*band,
			mat.ShadowColor[2]*shadeTex[2] + (1-mat.ShadowColor[2]*shadeTex[2])*band,
		}
	}

	var specFactor float32
	if ndl > 0 {
		if h, ok := toonNormalizeVec3(l.Add(v)); ok {
			ndh := n.Dot(h)
			if ndh > 0 {
				specRaw := float32(math.Pow(float64(ndh), float64(mat.EffectiveSpecularPower())))
				if mat.SpecularSmoothness <= 1e-5 {
					if specRaw >= mat.SpecularThreshold {
						specFactor = 1
					}
				} else {
					specFactor = toonSmoothstep(mat.SpecularThreshold-mat.SpecularSmoothness, mat.SpecularThreshold+mat.SpecularSmoothness, specRaw)
				}
			}
		}
	}

	ndv := clamp01(n.Dot(v))
	fresnel := 1 - ndv
	var rimFactor float32
	if mat.RimSmoothness <= 1e-5 {
		if fresnel >= mat.RimThreshold {
			rimFactor = 1
		}
	} else {
		rimFactor = toonSmoothstep(mat.RimThreshold-mat.RimSmoothness, mat.RimThreshold+mat.RimSmoothness, fresnel)
	}

	lightColor := [3]float32{in.LightColor.X, in.LightColor.Y, in.LightColor.Z}
	ambient := [3]float32{in.AmbientColor.X, in.AmbientColor.Y, in.AmbientColor.Z}
	if mat.GIEqualizationFactor > 0 {
		uni := mat.UniformGI
		if uni[0] == 0 && uni[1] == 0 && uni[2] == 0 {
			avg := (ambient[0] + ambient[1] + ambient[2]) / 3
			uni = [3]float32{avg, avg, avg}
		}
		for c := range 3 {
			ambient[c] = ambient[c]*(1-mat.GIEqualizationFactor) + uni[c]*mat.GIEqualizationFactor
		}
	}
	rimTex := [3]float32{1, 1, 1}
	if in.RimSample != nil {
		rimTex = *in.RimSample
	}
	var matcap [3]float32
	if in.MatcapSample != nil {
		for c := range 3 {
			matcap[c] = mat.MatcapFactor[c] * in.MatcapSample[c]
		}
	}
	var out [4]float32
	for c := range 3 {
		lighting := diffuseTint[c]*lightColor[c] + ambient[c]
		diff := albedo[c] * lighting
		spec := mat.SpecularColor[c] * lightColor[c] * specFactor
		rimLighting := 1 - mat.RimLightingMixFactor + mat.RimLightingMixFactor*lighting
		rim := mat.RimColor[c] * rimTex[c] * rimFactor * rimLighting
		out[c] = clamp01(diff + spec + rim + matcap[c])
	}
	out[3] = albedo[3]
	return out
}

// maxOutlineCoord bounds the position coordinates [SmoothOutlineNormals] accepts, so that a coordinate times 1e5 stays well inside the int64 range of its position keys.
const maxOutlineCoord = 1e12

const outlinePosScale = 1e5

const maxPooledOutlineVerts = 262144

type outlinePosKey struct {
	x, y, z int64
}

func quantizeOutlinePos(p math3d.Vec3) outlinePosKey {
	return outlinePosKey{
		x: int64(math.Round(float64(p.X) * outlinePosScale)),
		y: int64(math.Round(float64(p.Y) * outlinePosScale)),
		z: int64(math.Round(float64(p.Z) * outlinePosScale)),
	}
}

type smoothOutlineScratch struct {
	groups  []uint32
	buckets []uint32 // power-of-two open-addressing table: 0 = empty, else groupIdx+1
	reps    []uint32 // representative vertex index per unique quantized position group
	sums    []math3d.Vec3
}

var smoothOutlinePool = sync.Pool{
	New: func() any { return &smoothOutlineScratch{} },
}

// SmoothOutlineNormals returns a copy of m whose normals are averaged across vertices at the same position, so that the inverted-hull outline of a hard-edged mesh such as a box or a low-poly prop stays closed at its corners instead of splitting apart. Two vertices share a position when every coordinate rounds to the same multiple of 1e-5; positions that differ by less than that but round apart are kept separate, so split vertices should carry identical positions, as exporters write them. Each triangle adds the normal of each of its corners weighted by the corner's angle: the vertex normal when m has normals, the face normal otherwise. Triangulation therefore does not change the result, and every face meeting at a position counts by the angle it spans there. Positions, UVs, and Indices are copied without mutating m. It returns an error wrapping [ErrInvalidMesh] when m fails [Mesh.Validate] or a coordinate's magnitude exceeds 1e12.
func SmoothOutlineNormals(m Mesh) (Mesh, error) {
	normals, err := SmoothOutlineNormalsInto(nil, m)
	if err != nil {
		return Mesh{}, err
	}
	n := len(m.Positions)
	out := Mesh{
		Positions: make([]math3d.Vec3, n),
		Normals:   normals,
	}
	copy(out.Positions, m.Positions)
	if len(m.UVs) > 0 {
		out.UVs = make([]math3d.Vec2, len(m.UVs))
		copy(out.UVs, m.UVs)
	}
	if len(m.Indices) > 0 {
		out.Indices = make([]uint32, len(m.Indices))
		copy(out.Indices, m.Indices)
	}
	return out, nil
}

// SmoothOutlineNormalsInto computes the same angle-weighted, position-welded
// outline normals as [SmoothOutlineNormals] and writes them into dst (growing
// dst when cap(dst) < len(m.Positions)), returning a slice of length
// len(m.Positions) without copying Positions, UVs, or Indices. m is not
// mutated; dst must not alias m.Normals. It returns an error wrapping
// [ErrInvalidMesh] when m fails [Mesh.Validate] or a coordinate's magnitude
// exceeds 1e12.
func SmoothOutlineNormalsInto(dst []math3d.Vec3, m Mesh) ([]math3d.Vec3, error) {
	if err := m.Validate(); err != nil {
		return nil, err
	}
	pos := m.Positions
	for i, p := range pos {
		if toonAbs(p.X) > maxOutlineCoord || toonAbs(p.Y) > maxOutlineCoord || toonAbs(p.Z) > maxOutlineCoord {
			return nil, fmt.Errorf("%w: position %d = %v exceeds the outline smoothing range of ±%g", ErrInvalidMesh, i, p, float64(maxOutlineCoord))
		}
	}
	n := len(pos)
	if n == 0 {
		if dst != nil {
			return dst[:0], nil
		}
		return make([]math3d.Vec3, 0), nil
	}

	var normals []math3d.Vec3
	if cap(dst) >= n {
		normals = dst[:n]
	} else {
		normals = make([]math3d.Vec3, n)
	}

	sc := smoothOutlinePool.Get().(*smoothOutlineScratch)
	defer func() {
		if cap(sc.groups) <= maxPooledOutlineVerts && cap(sc.buckets) <= maxPooledOutlineVerts*4 {
			smoothOutlinePool.Put(sc)
		}
	}()

	if cap(sc.groups) < n {
		sc.groups = make([]uint32, n)
	} else {
		sc.groups = sc.groups[:n]
	}
	groups := sc.groups

	// Power-of-two open-addressing table at <= 50% load factor replaces
	// map[posKey]uint32, avoiding per-call map bucket allocations and map
	// runtime overhead. Storing one representative vertex index per group
	// (4 bytes vs 24 bytes for three int64s) cuts transient scratch RAM.
	tableSize := 16
	for tableSize < n*2 {
		tableSize <<= 1
	}
	if cap(sc.buckets) < tableSize {
		sc.buckets = make([]uint32, tableSize)
	} else {
		sc.buckets = sc.buckets[:tableSize]
		clear(sc.buckets)
	}
	buckets := sc.buckets
	mask := uint32(tableSize - 1)

	if cap(sc.reps) < n {
		sc.reps = make([]uint32, 0, n)
	} else {
		sc.reps = sc.reps[:0]
	}
	reps := sc.reps

	for i, p := range pos {
		k := quantizeOutlinePos(p)
		h := uint64(k.x)*0x9e3779b97f4a7c15 ^ uint64(k.y)*0xbf58476d1ce4e5b9 ^ uint64(k.z)*0x94d049bb133111eb
		h ^= h >> 32
		slot := uint32(h) & mask
		var g uint32
		for {
			entry := buckets[slot]
			if entry == 0 {
				g = uint32(len(reps))
				buckets[slot] = g + 1
				reps = append(reps, uint32(i))
				break
			}
			repPos := pos[reps[entry-1]]
			if repPos == p || quantizeOutlinePos(repPos) == k {
				g = entry - 1
				break
			}
			slot = (slot + 1) & mask
		}
		groups[i] = g
	}
	sc.reps = reps
	numGroups := len(reps)

	if cap(sc.sums) < numGroups {
		sc.sums = make([]math3d.Vec3, numGroups)
	} else {
		sc.sums = sc.sums[:numGroups]
		clear(sc.sums)
	}
	sums := sc.sums

	// Reuse normals (the output buffer) to cache normalized input normals during
	// triangle accumulation, eliminating a separate per-vertex scratch slice.
	hasNormals := len(m.Normals) == n
	if hasNormals {
		for i, nr := range m.Normals {
			if v, ok := toonNormalizeVec3(nr); ok {
				normals[i] = v
			} else {
				normals[i] = math3d.Vec3{}
			}
		}
	}

	clampAcos := func(dot float32) float32 {
		d := float64(dot)
		if d < -1 {
			d = -1
		} else if d > 1 {
			d = 1
		}
		return float32(math.Acos(d))
	}

	addTri := func(i0, i1, i2 int) {
		a, b, c := pos[i0], pos[i1], pos[i2]
		ab, ac := b.Sub(a), c.Sub(a)
		cross := ab.Cross(ac)
		crossLenSq := cross.LenSq()
		if !(crossLenSq > 1e-10) || isInf32(crossLenSq) {
			return
		}
		uAB, okAB := toonNormalizeVec3(ab)
		uAC, okAC := toonNormalizeVec3(ac)
		uBC, okBC := toonNormalizeVec3(c.Sub(b))

		var a0, a1, a2 float32
		if okAB && okAC {
			a0 = clampAcos(uAB.Dot(uAC))
		}
		if okBC && okAB {
			a1 = clampAcos(-uBC.Dot(uAB))
		}
		if okAC && okBC {
			a2 = clampAcos(uAC.Dot(uBC))
		}

		g0, g1, g2 := groups[i0], groups[i1], groups[i2]
		if hasNormals {
			sums[g0] = sums[g0].Add(normals[i0].Scale(a0))
			sums[g1] = sums[g1].Add(normals[i1].Scale(a1))
			sums[g2] = sums[g2].Add(normals[i2].Scale(a2))
		} else {
			fn := cross.Scale(1 / float32(math.Sqrt(float64(crossLenSq))))
			sums[g0] = sums[g0].Add(fn.Scale(a0))
			sums[g1] = sums[g1].Add(fn.Scale(a1))
			sums[g2] = sums[g2].Add(fn.Scale(a2))
		}
	}
	if len(m.Indices) > 0 {
		idx := m.Indices
		for i := 0; i+2 < len(idx); i += 3 {
			addTri(int(idx[i]), int(idx[i+1]), int(idx[i+2]))
		}
	} else {
		for i := 0; i+2 < n; i += 3 {
			addTri(i, i+1, i+2)
		}
	}

	for g := range numGroups {
		if avg, ok := toonNormalizeVec3(sums[g]); ok {
			sums[g] = avg
		} else {
			sums[g] = math3d.Vec3{}
		}
	}

	for i := range n {
		avg := sums[groups[i]]
		if avg != (math3d.Vec3{}) {
			normals[i] = avg
		} else if hasNormals {
			normals[i] = m.Normals[i]
		} else {
			normals[i] = math3d.Vec3{Y: 1}
		}
	}
	return normals, nil
}

// ToonMaterialBindingLayout creates the @group(1) bind group layout for [GPUToonMaterial]: binding 0 uniform buffer (vertex + fragment), followed by base, ramp, shade-multiply, shading-shift, matcap, rim-multiply, and UV-animation-mask textures and samplers (bindings 1..14, fragment-visible).
func ToonMaterialBindingLayout(cx *core.Scope, dev *gpu.Device) (*gpu.BindGroupLayout, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	return dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
		Label: "render3d.toon.material",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			{Binding: 5, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 6, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			{Binding: 7, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 8, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			{Binding: 9, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 10, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			{Binding: 11, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 12, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			{Binding: 13, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 14, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
	})
}

// ToonSceneBindingLayout creates the @group(2) bind group layout for a single [ToonSceneUniform] buffer (non-dynamic offset). For multi-object drawing within one render pass, see [ToonSceneDynamicBindingLayout] and [ToonRenderer].
func ToonSceneBindingLayout(cx *core.Scope, dev *gpu.Device) (*gpu.BindGroupLayout, error) {
	return toonSceneBindingLayout(cx, dev, false)
}

// ToonSceneDynamicBindingLayout creates the @group(2) bind group layout with a dynamic uniform offset, allowing one uniform buffer to supply distinct [ToonSceneUniform] transforms for many draws in the same render pass.
func ToonSceneDynamicBindingLayout(cx *core.Scope, dev *gpu.Device) (*gpu.BindGroupLayout, error) {
	return toonSceneBindingLayout(cx, dev, true)
}

func toonSceneBindingLayout(cx *core.Scope, dev *gpu.Device, dynamic bool) (*gpu.BindGroupLayout, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	label := "render3d.toon.scene"
	if dynamic {
		label = "render3d.toon.scene.dynamic"
	}
	return dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
		Label: label,
		Entries: []gpu.BindGroupLayoutEntry{{
			Binding:          0,
			Visibility:       gpu.StageVertex | gpu.StageFragment,
			Type:             gpu.BindingUniform,
			HasDynamicOffset: dynamic,
		}},
	})
}

// ToonMaterialOptions configures [NewGPUToonMaterial].
type ToonMaterialOptions struct {
	// Label prefixes GPU resource labels in capture tools.
	Label string
	// Layout is an optional shared layout from [ToonMaterialBindingLayout] or [ToonRenderer.MaterialLayout]. When nil, the material creates and owns its own layout.
	Layout *gpu.BindGroupLayout
	// Retained keeps a CPU shadow copy of the uniform buffer (and of the ramp sampler the material creates) so NSGo restores them after a device loss. The [MaterialDefaults] and any caller-supplied textures and samplers must be retained too for the bind group to come back.
	Retained bool
}

// GPUToonMaterial holds a [ToonMaterial]'s uniform buffer and its bind group for @group([ToonMaterialGroup]). Omitted textures and samplers come from a shared [MaterialDefaults]. Resources belong to the [core.Scope] passed to [NewGPUToonMaterial] and are released when that scope is disposed or when [GPUToonMaterial.Close] is called.
type GPUToonMaterial struct {
	mat      ToonMaterial
	layout   *gpu.BindGroupLayout
	ownLay   bool
	uniform  *gpu.Buffer
	group    *gpu.BindGroup
	rampSamp *gpu.Sampler
	scratch  [ToonUniformSize]byte
}

// NewGPUToonMaterial validates mat and allocates its uniform buffer and @group(1) bind group on dev, scoped to cx, binding defaults' 1x1 white textures and sampler for omitted textures and samplers, as [NewGPUMaterial] does. Create one [MaterialDefaults] per device and share it. Invalid parameters or defaults return an error wrapping [ErrInvalidToonMaterial] before touching the device.
func NewGPUToonMaterial(cx *core.Scope, dev *gpu.Device, defaults *MaterialDefaults, mat ToonMaterial, opts ToonMaterialOptions) (*GPUToonMaterial, error) {
	if err := mat.Validate(); err != nil {
		return nil, err
	}
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if !defaults.Valid() {
		return nil, fmt.Errorf("%w: material defaults are not valid", ErrInvalidToonMaterial)
	}
	if opts.Layout != nil && !opts.Layout.Valid() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid toon material bind group layout"}
	}

	label := opts.Label
	if label == "" {
		label = "render3d.toon.material"
	}

	gm := &GPUToonMaterial{mat: mat}
	cleanupOnErr := true
	defer func() {
		if cleanupOnErr {
			_ = gm.Close()
		}
	}()

	var err error
	if opts.Layout != nil {
		gm.layout = opts.Layout
	} else {
		gm.layout, err = ToonMaterialBindingLayout(cx, dev)
		if err != nil {
			return nil, err
		}
		gm.ownLay = true
	}

	data := mat.AppendUniformData(gm.scratch[:0])
	gm.uniform, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    label + " uniform",
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Data:     data,
		Retained: opts.Retained,
	})
	if err != nil {
		return nil, err
	}

	baseTex := defaults.WhiteSRGB().Texture()
	if mat.BaseColorTexture != nil {
		baseTex = mat.BaseColorTexture.Texture()
	}
	baseSamp := defaults.Sampler().Sampler()
	if mat.BaseColorSampler != nil {
		baseSamp = mat.BaseColorSampler.Sampler()
	}
	rampTex := defaults.WhiteLinear().Texture()
	rampSamp := defaults.Sampler().Sampler()
	if mat.RampTexture != nil {
		rampTex = mat.RampTexture.Texture()
		if mat.RampSampler == nil {
			rampOpts := SamplerLinearClamp()
			rampOpts.Label = label + " ramp sampler"
			rampOpts.Retained = opts.Retained
			gm.rampSamp, err = dev.CreateSampler(cx, rampOpts.Desc())
			if err != nil {
				return nil, err
			}
			rampSamp = gm.rampSamp
		}
	}
	if mat.RampSampler != nil {
		rampSamp = mat.RampSampler.Sampler()
	}

	shadeTex := defaults.WhiteSRGB().Texture()
	if mat.ShadeMultiplyTexture != nil {
		shadeTex = mat.ShadeMultiplyTexture.Texture()
	}
	shadeSamp := defaults.Sampler().Sampler()
	if mat.ShadeMultiplySampler != nil {
		shadeSamp = mat.ShadeMultiplySampler.Sampler()
	}
	shiftTex := defaults.WhiteLinear().Texture()
	if mat.ShadingShiftTexture != nil {
		shiftTex = mat.ShadingShiftTexture.Texture()
	}
	shiftSamp := defaults.Sampler().Sampler()
	if mat.ShadingShiftSampler != nil {
		shiftSamp = mat.ShadingShiftSampler.Sampler()
	}
	matcapTex := defaults.WhiteSRGB().Texture()
	if mat.MatcapTexture != nil {
		matcapTex = mat.MatcapTexture.Texture()
	}
	matcapSamp := defaults.Sampler().Sampler()
	if mat.MatcapSampler != nil {
		matcapSamp = mat.MatcapSampler.Sampler()
	}
	rimTex := defaults.WhiteSRGB().Texture()
	if mat.RimMultiplyTexture != nil {
		rimTex = mat.RimMultiplyTexture.Texture()
	}
	rimSamp := defaults.Sampler().Sampler()
	if mat.RimMultiplySampler != nil {
		rimSamp = mat.RimMultiplySampler.Sampler()
	}
	uvMaskTex := defaults.WhiteLinear().Texture()
	if mat.UVAnimationMaskTexture != nil {
		uvMaskTex = mat.UVAnimationMaskTexture.Texture()
	}
	uvMaskSamp := defaults.Sampler().Sampler()
	if mat.UVAnimationMaskSampler != nil {
		uvMaskSamp = mat.UVAnimationMaskSampler.Sampler()
	}

	gm.group, err = dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
		Label:  label,
		Layout: gm.layout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: gm.uniform, Offset: 0, Size: ToonUniformSize},
			{Binding: 1, Texture: baseTex},
			{Binding: 2, Sampler: baseSamp},
			{Binding: 3, Texture: rampTex},
			{Binding: 4, Sampler: rampSamp},
			{Binding: 5, Texture: shadeTex},
			{Binding: 6, Sampler: shadeSamp},
			{Binding: 7, Texture: shiftTex},
			{Binding: 8, Sampler: shiftSamp},
			{Binding: 9, Texture: matcapTex},
			{Binding: 10, Sampler: matcapSamp},
			{Binding: 11, Texture: rimTex},
			{Binding: 12, Sampler: rimSamp},
			{Binding: 13, Texture: uvMaskTex},
			{Binding: 14, Sampler: uvMaskSamp},
		},
	})
	if err != nil {
		return nil, err
	}

	cleanupOnErr = false
	return gm, nil
}

// Update validates mat and uploads its updated uniform parameters into m's uniform buffer on dev without allocating. It takes dev explicitly so a retained material remains updatable after a GPU device loss and restore. Texture and sampler handles bound in the bind group cannot be changed in-place; create a new [GPUToonMaterial] to swap textures or samplers.
func (m *GPUToonMaterial) Update(dev *gpu.Device, mat ToonMaterial) error {
	if m == nil || !m.Valid() {
		return fmt.Errorf("%w: material is not valid", ErrInvalidToonMaterial)
	}
	if err := mat.Validate(); err != nil {
		return err
	}
	if mat.BaseColorTexture != m.mat.BaseColorTexture ||
		mat.BaseColorSampler != m.mat.BaseColorSampler ||
		mat.RampTexture != m.mat.RampTexture ||
		mat.RampSampler != m.mat.RampSampler ||
		mat.ShadeMultiplyTexture != m.mat.ShadeMultiplyTexture ||
		mat.ShadeMultiplySampler != m.mat.ShadeMultiplySampler ||
		mat.ShadingShiftTexture != m.mat.ShadingShiftTexture ||
		mat.ShadingShiftSampler != m.mat.ShadingShiftSampler ||
		mat.MatcapTexture != m.mat.MatcapTexture ||
		mat.MatcapSampler != m.mat.MatcapSampler ||
		mat.RimMultiplyTexture != m.mat.RimMultiplyTexture ||
		mat.RimMultiplySampler != m.mat.RimMultiplySampler ||
		mat.UVAnimationMaskTexture != m.mat.UVAnimationMaskTexture ||
		mat.UVAnimationMaskSampler != m.mat.UVAnimationMaskSampler {
		return fmt.Errorf("%w: cannot swap bound textures or samplers in Update; create a new GPUToonMaterial", ErrInvalidToonMaterial)
	}
	if dev == nil {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	m.mat = mat
	data := mat.AppendUniformData(m.scratch[:0])
	dev.WriteBuffer(m.uniform, 0, data)
	return nil
}

// Bind binds the material's bind group at [ToonMaterialGroup] (group 1) on pass. It does nothing when m is not [GPUToonMaterial.Valid].
func (m *GPUToonMaterial) Bind(pass *gpu.RenderPass) {
	m.BindAt(pass, ToonMaterialGroup)
}

// BindAt binds the material's bind group at the specified group index on pass. It does nothing when m is not [GPUToonMaterial.Valid].
func (m *GPUToonMaterial) BindAt(pass *gpu.RenderPass, group uint32) {
	if !m.Valid() || pass == nil {
		return
	}
	pass.SetBindGroup(group, m.group)
}

// Material returns the latest [ToonMaterial] uploaded to m.
func (m *GPUToonMaterial) Material() ToonMaterial {
	if m == nil {
		return ToonMaterial{}
	}
	return m.mat
}

// HasOutline reports whether m's current material enables the inverted-hull outline pass.
func (m *GPUToonMaterial) HasOutline() bool {
	return m != nil && m.mat.HasOutline()
}

// Layout returns the bind group layout for @group([ToonMaterialGroup]).
func (m *GPUToonMaterial) Layout() *gpu.BindGroupLayout {
	if m == nil {
		return nil
	}
	return m.layout
}

// BindGroup returns the underlying [gpu.BindGroup], or nil for a nil receiver.
func (m *GPUToonMaterial) BindGroup() *gpu.BindGroup {
	if m == nil {
		return nil
	}
	return m.group
}

// ByteSize returns the GPU buffer memory owned by m (excluding shared defaults and caller-owned textures).
func (m *GPUToonMaterial) ByteSize() uint64 {
	if m == nil || m.uniform == nil {
		return 0
	}
	return m.uniform.Size()
}

// Valid reports whether m's GPU resources are open and belong to a live device.
func (m *GPUToonMaterial) Valid() bool {
	if m == nil || m.uniform == nil || m.group == nil {
		return false
	}
	if !m.uniform.Valid() || !m.group.Valid() {
		return false
	}
	if m.rampSamp != nil && !m.rampSamp.Valid() {
		return false
	}
	return true
}

// Close releases all GPU resources owned by m (never closing the shared defaults, caller-owned textures and samplers, or shared layouts). It is safe to call on a nil receiver or more than once.
func (m *GPUToonMaterial) Close() error {
	if m == nil {
		return nil
	}
	var err error
	if m.group != nil {
		err = errors.Join(err, m.group.Close())
	}
	if m.uniform != nil {
		err = errors.Join(err, m.uniform.Close())
	}
	if m.rampSamp != nil {
		err = errors.Join(err, m.rampSamp.Close())
	}
	if m.ownLay && m.layout != nil {
		err = errors.Join(err, m.layout.Close())
	}
	return err
}

// ToonPipelineOptions configures [NewToonPipeline] and [NewToonOutlinePipeline].
type ToonPipelineOptions struct {
	// Label names the pipeline in GPU capture tools.
	Label string
	// CameraLayout is the @group(0) bind group layout (from [CameraBuffer.Layout]).
	CameraLayout *gpu.BindGroupLayout
	// MaterialLayout is the @group(1) bind group layout (from [ToonMaterialBindingLayout] or [GPUToonMaterial.Layout]).
	MaterialLayout *gpu.BindGroupLayout
	// SceneLayout is the @group(2) bind group layout (from [ToonSceneBindingLayout] or [ToonSceneDynamicBindingLayout]).
	SceneLayout *gpu.BindGroupLayout
	// ColorFormat is the color attachment format; zero defaults to dev.SurfaceFormat().
	ColorFormat gpu.TextureFormat
	// DepthFormat is the depth attachment format (e.g. [gpu.FormatDepth24Plus]), or [gpu.FormatUndefined] for no depth buffer.
	DepthFormat gpu.TextureFormat
	// DoubleSided disables back-face culling (uses [gpu.CullNone] instead of [gpu.CullBack]) on the main cel-shaded pass. Ignored by [NewToonOutlinePipeline], which always uses [gpu.CullFront].
	DoubleSided bool
	// Blend sets an optional color blend state on the main cel-shaded pass (nil means opaque).
	Blend *gpu.BlendState
	// SampleCount is the MSAA sample count of the render pass the pipeline draws into, such as an [HDRTarget] or [MSAATarget] created with SampleCount 4; it is resolved with [ClampSampleCount], so 0 and 1 draw single-sampled and 2 or more draw 4x on a device with [gpu.Features].MSAA4x (#3687).
	SampleCount int
	// SkinLayout, when set, compiles [ToonSkinnedWGSL] (or [ToonSkinnedOutlineWGSL]) with this layout ([GPUSkinPalette.Layout]) at [ToonSkinGroup] and takes [SkinnedVertexLayout] vertices, so a [GPUSkinnedMesh] is cel-shaded and outlined in its pose. The vertex stage skins each vertex with the palette and then applies [ToonSceneUniform]'s model and normal matrices: use an identity model with [SkinJointMatrices] (world-space joints), or the mesh node's world matrix with mesh-local joints such as anim3d's Player.SkinMatricesForNode.
	SkinLayout *gpu.BindGroupLayout
	// Retained opts the pipeline into automatic recreation after a GPU device loss.
	Retained bool
	// ClipPlanesLayout, when set, binds a [GPUClipPlanes] layout at bind group 3 (cannot be combined with SkinLayout) and discards world-space clipped fragments. Zero overhead when nil.
	ClipPlanesLayout *gpu.BindGroupLayout
}

// toonPipelineShape returns the WGSL source, the bind group layouts and the vertex layout of a toon pipeline: static, or skinned when opts.SkinLayout is set.
func toonPipelineShape(opts ToonPipelineOptions, static, skinned string) (string, []*gpu.BindGroupLayout, gpu.VertexBufferLayout) {
	layouts := []*gpu.BindGroupLayout{opts.CameraLayout, opts.MaterialLayout, opts.SceneLayout}
	if opts.SkinLayout != nil {
		return skinned, append(layouts, opts.SkinLayout), SkinnedVertexLayout()
	}
	return static, layouts, MeshVertexLayout()
}

// NewToonPipeline compiles [ToonWGSL] and creates the main cel-shaded render pipeline on dev, scoped to cx. With [ToonPipelineOptions.SkinLayout] set it compiles [ToonSkinnedWGSL] and takes [SkinnedVertexLayout] vertices instead.
func NewToonPipeline(cx *core.Scope, dev *gpu.Device, opts ToonPipelineOptions) (*gpu.Pipeline, error) {
	if err := validateToonPipelineOpts(dev, opts); err != nil {
		return nil, err
	}
	src, layouts, vertexLayout := toonPipelineShape(opts, ToonWGSL, ToonSkinnedWGSL)
	if opts.ClipPlanesLayout != nil {
		if !opts.ClipPlanesLayout.Valid() {
			return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid clip planes bind group layout"}
		}
		if opts.SkinLayout != nil {
			return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: toon clip planes share bind group 3 with SkinLayout"}
		}
		var err error
		src, err = toonWithClipPlanes(src, uint32(len(layouts)))
		if err != nil {
			return nil, err
		}
		layouts = append(layouts, opts.ClipPlanesLayout)
	}
	mod, err := compileCachedWGSL(src)
	if err != nil {
		return nil, fmt.Errorf("render3d: compile toon shader: %w", err)
	}
	label := opts.Label
	if label == "" {
		label = "render3d.toon"
		if opts.ClipPlanesLayout != nil {
			label += ".clip"
		}
	}
	cull := gpu.CullBack
	if opts.DoubleSided {
		cull = gpu.CullNone
	}
	colorFmt := opts.ColorFormat
	if colorFmt == gpu.FormatUndefined {
		colorFmt = dev.SurfaceFormat()
	}
	desc := gpu.PipelineDesc{
		Label:         label,
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Layouts:       layouts,
		VertexBuffers: []gpu.VertexBufferLayout{vertexLayout},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: cull},
		Targets:       []gpu.ColorTargetState{{Format: colorFmt, Blend: opts.Blend, WriteMask: gpu.ColorWriteAll}},
		SampleCount:   ClampSampleCount(dev, opts.SampleCount),
		Retained:      opts.Retained,
	}
	if opts.DepthFormat != gpu.FormatUndefined {
		desc.DepthStencil = &gpu.DepthStencilState{
			Format:       opts.DepthFormat,
			DepthWrite:   true,
			DepthCompare: gpu.CompareLess,
		}
	}
	return dev.CreatePipeline(cx, desc)
}

// NewToonOutlinePipeline compiles [ToonOutlineWGSL] and creates the inverted-hull outline render pipeline ([gpu.CullFront]) on dev, scoped to cx. With [ToonPipelineOptions.SkinLayout] set it compiles [ToonSkinnedOutlineWGSL] and takes [SkinnedVertexLayout] vertices instead.
func NewToonOutlinePipeline(cx *core.Scope, dev *gpu.Device, opts ToonPipelineOptions) (*gpu.Pipeline, error) {
	if err := validateToonPipelineOpts(dev, opts); err != nil {
		return nil, err
	}
	src, layouts, vertexLayout := toonPipelineShape(opts, ToonOutlineWGSL, ToonSkinnedOutlineWGSL)
	if opts.ClipPlanesLayout != nil {
		if !opts.ClipPlanesLayout.Valid() {
			return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid clip planes bind group layout"}
		}
		if opts.SkinLayout != nil {
			return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: toon clip planes share bind group 3 with SkinLayout"}
		}
		var err error
		src, err = toonWithClipPlanes(src, uint32(len(layouts)))
		if err != nil {
			return nil, err
		}
		layouts = append(layouts, opts.ClipPlanesLayout)
	}
	mod, err := compileCachedWGSL(src)
	if err != nil {
		return nil, fmt.Errorf("render3d: compile toon outline shader: %w", err)
	}
	label := opts.Label
	if label == "" {
		label = "render3d.toon.outline"
		if opts.ClipPlanesLayout != nil {
			label += ".clip"
		}
	}
	colorFmt := opts.ColorFormat
	if colorFmt == gpu.FormatUndefined {
		colorFmt = dev.SurfaceFormat()
	}
	desc := gpu.PipelineDesc{
		Label:         label,
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_outline"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_outline"},
		Layouts:       layouts,
		VertexBuffers: []gpu.VertexBufferLayout{vertexLayout},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullFront},
		Targets:       []gpu.ColorTargetState{{Format: colorFmt, Blend: opts.Blend, WriteMask: gpu.ColorWriteAll}},
		SampleCount:   ClampSampleCount(dev, opts.SampleCount),
		Retained:      opts.Retained,
	}
	if opts.DepthFormat != gpu.FormatUndefined {
		desc.DepthStencil = &gpu.DepthStencilState{
			Format:       opts.DepthFormat,
			DepthWrite:   true,
			DepthCompare: gpu.CompareLess,
		}
	}
	return dev.CreatePipeline(cx, desc)
}

func validateToonPipelineOpts(dev *gpu.Device, opts ToonPipelineOptions) error {
	if dev == nil {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if opts.CameraLayout == nil || !opts.CameraLayout.Valid() {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid camera bind group layout"}
	}
	if opts.MaterialLayout == nil || !opts.MaterialLayout.Valid() {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid toon material bind group layout"}
	}
	if opts.SceneLayout == nil || !opts.SceneLayout.Valid() {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid toon scene bind group layout"}
	}
	if opts.SkinLayout != nil && !opts.SkinLayout.Valid() {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid toon skin bind group layout"}
	}
	return nil
}

// ToonDraw describes one cel-shaded object submitted to [ToonRenderer.Draw].
type ToonDraw struct {
	// Mesh is the main surface geometry drawn in the cel-shaded pass (and in the outline pass when OutlineMesh is nil).
	Mesh *GPUMesh
	// OutlineMesh is an optional mesh (for example built with [SmoothOutlineNormals]) drawn in the inverted-hull outline pass. When nil, Mesh is used.
	OutlineMesh *GPUMesh
	// Material supplies the cel-shading and outline parameters.
	Material *GPUToonMaterial
	// Transform is the object's world-space model matrix. A zero matrix is treated as [math3d.Mat4Identity].
	Transform math3d.Mat4
}

// ToonSkinnedDraw describes one skinned cel-shaded object submitted to [ToonRenderer.DrawSkinned] (#3636).
type ToonSkinnedDraw struct {
	// Mesh is the skinned surface geometry drawn in the cel-shaded pass (and in the outline pass when OutlineMesh is nil).
	Mesh *GPUSkinnedMesh
	// OutlineMesh is an optional skinned mesh with the same joints, for example one whose normals were smoothed, drawn in the inverted-hull outline pass. When nil, Mesh is used.
	OutlineMesh *GPUSkinnedMesh
	// Palette holds the pose's joint matrices and is bound at [ToonSkinGroup] for both passes.
	Palette *GPUSkinPalette
	// Material supplies the cel-shading and outline parameters.
	Material *GPUToonMaterial
	// Transform is applied after skinning: identity (or zero, which is treated as [math3d.Mat4Identity]) when Palette holds world-space joints from [SkinJointMatrices], or the mesh node's world matrix when it holds mesh-local joints.
	Transform math3d.Mat4
}

// ToonRendererOptions configures [NewToonRenderer].
type ToonRendererOptions struct {
	// Label prefixes GPU resource labels in capture tools.
	Label string
	// CameraLayout is the @group(0) layout from [CameraBuffer.Layout] (required).
	CameraLayout *gpu.BindGroupLayout
	// ColorFormat is the color attachment format; zero defaults to dev.SurfaceFormat().
	ColorFormat gpu.TextureFormat
	// DepthFormat is the depth attachment format (e.g. [gpu.FormatDepth24Plus]), or [gpu.FormatUndefined] without depth.
	DepthFormat gpu.TextureFormat
	// DoubleSided disables back-face culling on the main cel-shaded pass.
	DoubleSided bool
	// SkinLayout, when set, also builds the skinned toon and outline pipelines ([ToonPipelineOptions.SkinLayout]) so [ToonRenderer.DrawSkinned] can draw [GPUSkinnedMesh] values. Pass the layout of any [GPUSkinPalette] ([GPUSkinPalette.Layout]); every palette has the same layout shape.
	SkinLayout *gpu.BindGroupLayout
	// InitialCapacity is the starting number of per-draw transform slots in the dynamic scene uniform buffer (defaults to 32). The buffer grows when the draws of one frame need more slots.
	InitialCapacity int
	// Retained opts owned pipelines, layouts, and uniform buffers into automatic restoration across GPU device loss.
	Retained bool
}

// ToonRenderer manages both the inverted-hull outline pipeline and main cel-shaded pipeline together with a dynamic-offset per-draw scene uniform buffer, drawing outlines first and cel-shaded surfaces second in a single render pass (#262). Both pipelines draw opaque, with depth writes; for blended toon surfaces build pipelines with [NewToonPipeline] and [NewToonOutlinePipeline] and a [ToonPipelineOptions.Blend].
type ToonRenderer struct {
	cx       *core.Scope
	label    string
	retained bool

	matLayout       *gpu.BindGroupLayout
	sceneLayout     *gpu.BindGroupLayout
	toonPipeline    *gpu.Pipeline
	outlinePipeline *gpu.Pipeline
	// skinToonPipeline and skinOutlinePipeline are the skinned variants, built only when [ToonRendererOptions.SkinLayout] is set.
	skinToonPipeline    *gpu.Pipeline
	skinOutlinePipeline *gpu.Pipeline

	sceneStride uint32
	sceneCap    int
	sceneBuf    *gpu.Buffer
	sceneGroup  *gpu.BindGroup
	staging     []byte
	order       []int

	// cursor is the first scene slot of sceneBuf no Draw has used since the last Begin. Every Draw writes its slots after the previous one's, because buffer writes are applied before the submission's commands and a later write to the same slots would replace the transforms an earlier Draw recorded.
	cursor int
	// lastFrame is dev.FrameIndex() at the last Draw, so Draw can rewind on its own when a gpu.Frame has been submitted in between.
	lastFrame uint64
	drawn     bool
	// retired holds the scene buffers and bind groups a Draw outgrew while earlier draws of the same frame still reference them; Begin closes them.
	retired []toonSceneSlots
}

type toonSceneSlots struct {
	buf   *gpu.Buffer
	group *gpu.BindGroup
}

// NewToonRenderer creates the shared material/scene layouts, both toon and outline pipelines, and the dynamic scene uniform buffer on dev, scoped to cx.
func NewToonRenderer(cx *core.Scope, dev *gpu.Device, opts ToonRendererOptions) (*ToonRenderer, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if opts.CameraLayout == nil || !opts.CameraLayout.Valid() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid camera bind group layout"}
	}
	label := opts.Label
	if label == "" {
		label = "render3d.toon"
	}
	capSlots := opts.InitialCapacity
	if capSlots <= 0 {
		capSlots = 32
	}

	r := &ToonRenderer{
		cx:       cx,
		label:    label,
		retained: opts.Retained,
	}
	cleanupOnErr := true
	defer func() {
		if cleanupOnErr {
			_ = r.Close()
		}
	}()

	var err error
	r.matLayout, err = ToonMaterialBindingLayout(cx, dev)
	if err != nil {
		return nil, err
	}
	r.sceneLayout, err = ToonSceneDynamicBindingLayout(cx, dev)
	if err != nil {
		return nil, err
	}

	pipeOpts := ToonPipelineOptions{
		Label:          label,
		CameraLayout:   opts.CameraLayout,
		MaterialLayout: r.matLayout,
		SceneLayout:    r.sceneLayout,
		ColorFormat:    opts.ColorFormat,
		DepthFormat:    opts.DepthFormat,
		DoubleSided:    opts.DoubleSided,
		Retained:       opts.Retained,
	}
	r.toonPipeline, err = NewToonPipeline(cx, dev, pipeOpts)
	if err != nil {
		return nil, err
	}
	pipeOpts.Label = label + ".outline"
	r.outlinePipeline, err = NewToonOutlinePipeline(cx, dev, pipeOpts)
	if err != nil {
		return nil, err
	}
	if opts.SkinLayout != nil {
		pipeOpts.SkinLayout = opts.SkinLayout
		pipeOpts.Label = label + ".skinned"
		r.skinToonPipeline, err = NewToonPipeline(cx, dev, pipeOpts)
		if err != nil {
			return nil, err
		}
		pipeOpts.Label = label + ".skinned.outline"
		r.skinOutlinePipeline, err = NewToonOutlinePipeline(cx, dev, pipeOpts)
		if err != nil {
			return nil, err
		}
	}

	align := dev.Limits().MinUniformBufferAlignment
	if align == 0 {
		align = 256
	}
	r.sceneStride = toonAlignUp(ToonSceneUniformSize, align)
	if err := r.ensureSceneCapacity(dev, capSlots); err != nil {
		return nil, err
	}

	cleanupOnErr = false
	return r, nil
}

// MaterialLayout returns the @group([ToonMaterialGroup]) layout to pass in [ToonMaterialOptions.Layout] when creating [GPUToonMaterial] instances for this renderer.
func (r *ToonRenderer) MaterialLayout() *gpu.BindGroupLayout {
	if r == nil {
		return nil
	}
	return r.matLayout
}

// NewMaterial is a convenience wrapper around [NewGPUToonMaterial] that binds mat to r's [ToonRenderer.MaterialLayout] and inherits r's Retained setting.
func (r *ToonRenderer) NewMaterial(cx *core.Scope, dev *gpu.Device, defaults *MaterialDefaults, mat ToonMaterial, label string) (*GPUToonMaterial, error) {
	if r == nil || !r.Valid() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: toon renderer is not valid"}
	}
	return NewGPUToonMaterial(cx, dev, defaults, mat, ToonMaterialOptions{
		Label:    label,
		Layout:   r.matLayout,
		Retained: r.retained,
	})
}

// ToonPipeline returns the main cel-shaded pipeline.
func (r *ToonRenderer) ToonPipeline() *gpu.Pipeline {
	if r == nil {
		return nil
	}
	return r.toonPipeline
}

// OutlinePipeline returns the inverted-hull outline pipeline.
func (r *ToonRenderer) OutlinePipeline() *gpu.Pipeline {
	if r == nil {
		return nil
	}
	return r.outlinePipeline
}

// SkinnedToonPipeline returns the skinned cel-shaded pipeline, or nil when r was created without [ToonRendererOptions.SkinLayout].
func (r *ToonRenderer) SkinnedToonPipeline() *gpu.Pipeline {
	if r == nil {
		return nil
	}
	return r.skinToonPipeline
}

// SkinnedOutlinePipeline returns the skinned inverted-hull outline pipeline, or nil when r was created without [ToonRendererOptions.SkinLayout].
func (r *ToonRenderer) SkinnedOutlinePipeline() *gpu.Pipeline {
	if r == nil {
		return nil
	}
	return r.skinOutlinePipeline
}

// Valid reports whether all GPU resources owned by r are open and belong to a live device.
func (r *ToonRenderer) Valid() bool {
	if r == nil {
		return false
	}
	return r.matLayout != nil && r.matLayout.Valid() &&
		r.sceneLayout != nil && r.sceneLayout.Valid() &&
		r.toonPipeline != nil && r.toonPipeline.Valid() &&
		r.outlinePipeline != nil && r.outlinePipeline.Valid() &&
		r.sceneBuf != nil && r.sceneBuf.Valid() &&
		r.sceneGroup != nil && r.sceneGroup.Valid()
}

// Begin starts a new frame: the next Draw reuses the scene uniform slots from the start of the buffer, and scene buffers that a Draw outgrew during the previous frame are released. Call it once per frame, after the previous frame's submission and before its first Draw, when submitting with [gpu.Device.Submit] directly. Inside a [gpu.Frame] (for example a [gpu.View] OnFrame callback) Draw rewinds on its own when [gpu.Device.FrameIndex] advances, so calling Begin there is optional.
func (r *ToonRenderer) Begin() {
	if r == nil {
		return
	}
	r.cursor = 0
	r.drawn = false
	for _, s := range r.retired {
		_ = s.group.Close()
		_ = s.buf.Close()
	}
	clear(r.retired)
	r.retired = r.retired[:0]
}

// Draw writes per-draw transform/light uniforms and records the inverted-hull outline pass followed by the main cel-shaded pass into pass. Draws with invalid meshes or materials are skipped. Draw may run any number of times between two submissions, into one pass or several: each call writes its uniforms to slots no earlier call of the frame uses (see [ToonRenderer.Begin]). It returns a [gpu.Error] when r, dev, pass, or camGroup is nil, closed, or lost, an error wrapping [ErrInvalidLight] when light is invalid, and the error from growing the uniform buffer.
func (r *ToonRenderer) Draw(dev *gpu.Device, pass *gpu.RenderPass, camGroup *gpu.BindGroup, light ToonLight, draws ...ToonDraw) error {
	return r.record(dev, pass, camGroup, light, toonDrawBatch{
		n:         len(draws),
		valid:     func(i int) bool { return draws[i].Mesh.Valid() && draws[i].Material.Valid() },
		material:  func(i int) *GPUToonMaterial { return draws[i].Material },
		transform: func(i int) math3d.Mat4 { return draws[i].Transform },
		drawOutline: func(pass *gpu.RenderPass, i int) {
			m := draws[i].OutlineMesh
			if m == nil {
				m = draws[i].Mesh
			}
			if m.Valid() {
				m.Draw(pass)
			}
		},
		drawMain: func(pass *gpu.RenderPass, i int) { draws[i].Mesh.Draw(pass) },
	})
}

// DrawSkinned is [ToonRenderer.Draw] for skinned meshes (#3636): it records the skinned inverted-hull outline pass and then the skinned cel-shaded pass, binding each draw's [GPUSkinPalette] at [ToonSkinGroup], so the outline and the bands follow the pose. Draws with an invalid mesh, palette or material are skipped. It shares Draw's per-frame uniform slots, so Draw and DrawSkinned can be mixed in one frame. It returns the errors Draw returns, and a [gpu.Error] when r was created without [ToonRendererOptions.SkinLayout].
func (r *ToonRenderer) DrawSkinned(dev *gpu.Device, pass *gpu.RenderPass, camGroup *gpu.BindGroup, light ToonLight, draws ...ToonSkinnedDraw) error {
	if r != nil && r.Valid() && (r.skinToonPipeline == nil || !r.skinToonPipeline.Valid() || r.skinOutlinePipeline == nil || !r.skinOutlinePipeline.Valid()) {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: toon renderer has no skinned pipelines; set ToonRendererOptions.SkinLayout"}
	}
	return r.record(dev, pass, camGroup, light, toonDrawBatch{
		n:       len(draws),
		skinned: true,
		valid: func(i int) bool {
			return draws[i].Mesh.Valid() && draws[i].Material.Valid() && draws[i].Palette.Valid()
		},
		material:  func(i int) *GPUToonMaterial { return draws[i].Material },
		transform: func(i int) math3d.Mat4 { return draws[i].Transform },
		drawOutline: func(pass *gpu.RenderPass, i int) {
			m := draws[i].OutlineMesh
			if m == nil {
				m = draws[i].Mesh
			}
			if m.Valid() {
				pass.SetBindGroup(ToonSkinGroup, draws[i].Palette.BindGroup())
				m.Draw(pass)
			}
		},
		drawMain: func(pass *gpu.RenderPass, i int) {
			pass.SetBindGroup(ToonSkinGroup, draws[i].Palette.BindGroup())
			draws[i].Mesh.Draw(pass)
		},
	})
}

// toonDrawBatch is one Draw or DrawSkinned call's draws, seen through accessors so [ToonRenderer.record] writes the scene slots and records both passes the same way for static and skinned meshes.
type toonDrawBatch struct {
	n           int
	skinned     bool
	valid       func(i int) bool
	material    func(i int) *GPUToonMaterial
	transform   func(i int) math3d.Mat4
	drawOutline func(pass *gpu.RenderPass, i int)
	drawMain    func(pass *gpu.RenderPass, i int)
}

// record validates the inputs, writes one scene uniform slot per draw after the frame's earlier draws, and records the outline pass followed by the cel-shaded pass.
func (r *ToonRenderer) record(dev *gpu.Device, pass *gpu.RenderPass, camGroup *gpu.BindGroup, light ToonLight, b toonDrawBatch) error {
	if r == nil || !r.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: toon renderer is closed or its device is lost"}
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if pass == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil render pass"}
	}
	if camGroup == nil || !camGroup.Valid() {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid camera bind group"}
	}
	if err := light.Validate(); err != nil {
		return err
	}
	if b.n == 0 {
		return nil
	}
	outlinePipe, mainPipe := r.outlinePipeline, r.toonPipeline
	if b.skinned {
		outlinePipe, mainPipe = r.skinOutlinePipeline, r.skinToonPipeline
	}
	if r.drawn && dev.FrameIndex() != r.lastFrame {
		r.Begin()
	}
	r.lastFrame = dev.FrameIndex()
	r.drawn = true
	if err := r.ensureSceneCapacity(dev, r.cursor+b.n); err != nil {
		return err
	}
	base := r.cursor

	stride := int(r.sceneStride)
	totalBytes := b.n * stride
	if cap(r.staging) < totalBytes {
		r.staging = make([]byte, totalBytes)
	} else {
		r.staging = r.staging[:totalBytes]
	}

	anyValid := false
	anyOutline := false
	anyQueueOffset := false
	for i := range b.n {
		if !b.valid(i) {
			continue
		}
		anyValid = true
		mat := b.material(i)
		if mat.HasOutline() {
			anyOutline = true
		}
		if mat.mat.RenderQueueOffset != 0 {
			anyQueueOffset = true
		}
		off := i * stride
		u := NewToonSceneUniform(b.transform(i), light)
		u.AppendUniformData(r.staging[off:off])
	}
	if !anyValid {
		return nil
	}

	dev.WriteBuffer(r.sceneBuf, uint64(base)*uint64(r.sceneStride), r.staging)
	r.cursor = base + b.n

	r.order = r.order[:0]
	for i := range b.n {
		r.order = append(r.order, i)
	}
	if anyQueueOffset {
		slices.SortStableFunc(r.order, func(i, j int) int {
			var qi, qj int
			if b.valid(i) {
				qi = b.material(i).mat.RenderQueueOffset
			}
			if b.valid(j) {
				qj = b.material(j).mat.RenderQueueOffset
			}
			if qi < qj {
				return -1
			}
			if qi > qj {
				return 1
			}
			return 0
		})
	}

	if anyOutline {
		pass.SetPipeline(outlinePipe)
		pass.SetBindGroup(CameraGroup, camGroup)
		for _, i := range r.order {
			if !b.valid(i) || !b.material(i).HasOutline() {
				continue
			}
			b.material(i).Bind(pass)
			pass.SetBindGroup(ToonSceneGroup, r.sceneGroup, uint32(base+i)*r.sceneStride)
			b.drawOutline(pass, i)
		}
	}

	pass.SetPipeline(mainPipe)
	pass.SetBindGroup(CameraGroup, camGroup)
	for _, i := range r.order {
		if !b.valid(i) {
			continue
		}
		b.material(i).Bind(pass)
		pass.SetBindGroup(ToonSceneGroup, r.sceneGroup, uint32(base+i)*r.sceneStride)
		b.drawMain(pass, i)
	}
	return nil
}

// Close releases all GPU resources owned by r. It is safe to call on a nil receiver or more than once.
func (r *ToonRenderer) Close() error {
	if r == nil {
		return nil
	}
	var err error
	for _, s := range r.retired {
		err = errors.Join(err, s.group.Close(), s.buf.Close())
	}
	r.retired = nil
	if r.sceneGroup != nil {
		err = errors.Join(err, r.sceneGroup.Close())
	}
	if r.sceneBuf != nil {
		err = errors.Join(err, r.sceneBuf.Close())
	}
	if r.outlinePipeline != nil {
		err = errors.Join(err, r.outlinePipeline.Close())
	}
	if r.toonPipeline != nil {
		err = errors.Join(err, r.toonPipeline.Close())
	}
	if r.skinOutlinePipeline != nil {
		err = errors.Join(err, r.skinOutlinePipeline.Close())
	}
	if r.skinToonPipeline != nil {
		err = errors.Join(err, r.skinToonPipeline.Close())
	}
	if r.sceneLayout != nil {
		err = errors.Join(err, r.sceneLayout.Close())
	}
	if r.matLayout != nil {
		err = errors.Join(err, r.matLayout.Close())
	}
	return err
}

func (r *ToonRenderer) ensureSceneCapacity(dev *gpu.Device, need int) error {
	if need <= r.sceneCap && r.sceneBuf != nil && r.sceneBuf.Valid() && r.sceneGroup != nil && r.sceneGroup.Valid() {
		return nil
	}
	if need > MaxToonDrawsPerFrame {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: fmt.Sprintf("render3d: %d toon draws since the last ToonRenderer.Begin exceed MaxToonDrawsPerFrame (%d); call Begin once per frame", need, MaxToonDrawsPerFrame)}
	}
	nextCap := max(r.sceneCap*2, need)
	if nextCap < 32 {
		nextCap = 32
	}
	buf, err := dev.CreateBuffer(r.cx, gpu.BufferDesc{
		Label:    r.label + " scene",
		Size:     uint64(nextCap) * uint64(r.sceneStride),
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Retained: r.retained,
	})
	if err != nil {
		return err
	}
	group, err := dev.CreateBindGroupDesc(r.cx, gpu.BindGroupDesc{
		Label:  r.label + " scene",
		Layout: r.sceneLayout,
		Entries: []gpu.BindGroupEntry{{
			Binding: 0,
			Buffer:  buf,
			Offset:  0,
			Size:    ToonSceneUniformSize,
		}},
	})
	if err != nil {
		_ = buf.Close()
		return err
	}
	if r.sceneGroup != nil && r.sceneBuf != nil {
		if r.cursor > 0 {
			// Draws already recorded this frame still bind the old buffer, so it stays open until Begin.
			r.retired = append(r.retired, toonSceneSlots{buf: r.sceneBuf, group: r.sceneGroup})
		} else {
			_ = r.sceneGroup.Close()
			_ = r.sceneBuf.Close()
		}
	}
	r.sceneBuf = buf
	r.sceneGroup = group
	r.sceneCap = nextCap
	r.cursor = 0
	return nil
}

func toonAlignUp(n, align uint32) uint32 {
	if align <= 1 {
		return n
	}
	rem := n % align
	if rem == 0 {
		return n
	}
	return n + (align - rem)
}

func toonSmoothstep(edge0, edge1, x float32) float32 {
	denom := edge1 - edge0
	if denom < 1e-5 {
		denom = 1e-5
	}
	t := clamp01((x - edge0) / denom)
	return t * t * (3 - 2*t)
}

func toonNormalizeVec3(v math3d.Vec3) (math3d.Vec3, bool) {
	l := v.LenSq()
	if !(l > 1e-10) || isInf32(l) {
		return math3d.Vec3{}, false
	}
	return v.Scale(1 / float32(math.Sqrt(float64(l)))), true
}

func toonNormalMatrix(model math3d.Mat4) math3d.Mat4 {
	inv, ok := model.Inverse()
	if !ok {
		return math3d.Mat4Identity()
	}
	tr := inv.Transpose()
	return math3d.Mat4FromCols(
		math3d.Vec4{X: tr.At(0, 0), Y: tr.At(1, 0), Z: tr.At(2, 0), W: 0},
		math3d.Vec4{X: tr.At(0, 1), Y: tr.At(1, 1), Z: tr.At(2, 1), W: 0},
		math3d.Vec4{X: tr.At(0, 2), Y: tr.At(1, 2), Z: tr.At(2, 2), W: 0},
		math3d.Vec4{X: 0, Y: 0, Z: 0, W: 1},
	)
}

func toonAbs(v float32) float32 { return float32(math.Abs(float64(v))) }
