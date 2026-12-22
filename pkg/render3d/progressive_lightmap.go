package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sync"
	"unsafe"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ErrInvalidProgressiveLightMap is wrapped by validation and runtime errors returned by
// [ProgressiveLightMapOptions], [ProgressiveLightConfig], [ProgressiveLightMapMesh], and [ProgressiveLightMap].
var ErrInvalidProgressiveLightMap = errors.New("render3d: invalid progressive lightmap")

const (
	plmMinResolution        = 16
	plmMaxResolution        = 2048
	plmDefaultResolution    = 512
	plmDefaultShadowRes     = 512
	plmDefaultMaxSamples    = 64
	plmDefaultVPLSamples    = 8
	plmMaxVPLSamples        = 16
	plmMaxDilationPasses    = 4
	plmDefaultDilation      = 1
	plmDefaultLightSpread   = float32(0.25)
	plmDefaultBounceInt     = float32(0.65)
	plmDefaultShadowBias    = float32(0.002)
	plmDefaultNormalBias    = float32(0.02)
	plmResourceOwner        = "progressive_lightmap"
	plmInitialRingCap       = 128
	plmRSMExtraUniformSize  = 3*64 + 5*16 // 272 bytes (light_vp, model, normal_mat, uv_xform, albedo_flags, emissive_bounce, light_dir_int, light_color)
	plmSkyDepthUniformSize  = 2 * 64      // 128 bytes: sky_vp, model
	plmAccumUniformSize     = 4*64 + 7*16 // 368 bytes
	plmDilateUniformSize    = 16          // 16 bytes
	plmMaxUniformSize       = plmAccumUniformSize
	plmDefaultCasterAlbedo  = float32(0.8)
	plmBounceFeedbackFactor = float32(0.75)
)

const plmRSMCommonWGSL = `
struct PLMRSMUniform {
	light_vp: mat4x4<f32>,
	model: mat4x4<f32>,
	normal_mat: mat4x4<f32>,
	uv_transform: vec4<f32>,   // xy=scale, zw=offset
	albedo_flags: vec4<f32>,   // rgb=albedo, w=has_prev_lm (0 or 1)
	emissive_bounce: vec4<f32>,// rgb=emissive, w=bounce_feedback_scale
	light_dir_int: vec4<f32>,  // xyz=to_light, w=light_intensity
	light_color: vec4<f32>,    // rgb=light_color, w=0
}

@group(0) @binding(0) var<uniform> u: PLMRSMUniform;
@group(1) @binding(0) var prev_lm_tex: texture_2d<f32>;
@group(1) @binding(1) var linear_samp: sampler;

struct PLMRSMOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world_pos: vec3<f32>,
	@location(1) world_norm: vec3<f32>,
	@location(2) uv1: vec2<f32>,
}

struct PLMRSMFragOut {
	@location(0) flux: vec4<f32>,
	@location(1) pos: vec4<f32>,
	@location(2) norm: vec4<f32>,
}

@fragment
fn fs_plm_rsm(in: PLMRSMOut) -> PLMRSMFragOut {
	var out: PLMRSMFragOut;
	var n = vec3<f32>(0.0, 1.0, 0.0);
	let n_len2 = dot(in.world_norm, in.world_norm);
	if (n_len2 > 1e-12) {
		n = in.world_norm / sqrt(n_len2);
	}
	let ndotl = max(dot(n, u.light_dir_int.xyz), 0.0);
	let direct_flux = u.albedo_flags.rgb * u.light_color.rgb * (u.light_dir_int.w * ndotl);

	var bounce_flux = vec3<f32>(0.0, 0.0, 0.0);
	if (u.albedo_flags.w > 0.5) {
		let lm_uv = in.uv1 * u.uv_transform.xy + u.uv_transform.zw;
		let prev = textureSampleLevel(prev_lm_tex, linear_samp, lm_uv, 0.0);
		if (prev.a > 0.5) {
			let clamped_prev = clamp(prev.rgb, vec3<f32>(0.0, 0.0, 0.0), vec3<f32>(8.0, 8.0, 8.0));
			bounce_flux = clamped_prev * u.albedo_flags.rgb * u.emissive_bounce.w;
		}
	}

	let total_flux = direct_flux + u.emissive_bounce.rgb + bounce_flux;
	out.flux = vec4<f32>(total_flux, 1.0);
	out.pos = vec4<f32>(in.world_pos, 1.0);
	out.norm = vec4<f32>(n, 1.0);
	return out;
}
`

const plmRSMLightmapWGSL = plmRSMCommonWGSL + `
struct PLMRSMLightmapIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv0: vec2<f32>,
	@location(3) uv1: vec2<f32>,
}

@vertex
fn vs_plm_rsm_lm(in: PLMRSMLightmapIn) -> PLMRSMOut {
	var out: PLMRSMOut;
	let world = u.model * vec4<f32>(in.pos, 1.0);
	out.clip = u.light_vp * world;
	out.world_pos = world.xyz;
	out.world_norm = (u.normal_mat * vec4<f32>(in.normal, 0.0)).xyz;
	out.uv1 = in.uv1;
	return out;
}
`

const plmRSMBasicWGSL = plmRSMCommonWGSL + `
struct PLMRSMBasicIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv0: vec2<f32>,
}

@vertex
fn vs_plm_rsm_basic(in: PLMRSMBasicIn) -> PLMRSMOut {
	var out: PLMRSMOut;
	let world = u.model * vec4<f32>(in.pos, 1.0);
	out.clip = u.light_vp * world;
	out.world_pos = world.xyz;
	out.world_norm = (u.normal_mat * vec4<f32>(in.normal, 0.0)).xyz;
	out.uv1 = in.uv0;
	return out;
}
`

const plmSkyDepthWGSL = `
struct PLMSkyDepthUniform {
	sky_vp: mat4x4<f32>,
	model: mat4x4<f32>,
}

@group(0) @binding(0) var<uniform> u: PLMSkyDepthUniform;

struct PLMSkyIn {
	@location(0) pos: vec3<f32>,
}

@vertex
fn vs_plm_sky_depth(in: PLMSkyIn) -> @builtin(position) vec4<f32> {
	let world = u.model * vec4<f32>(in.pos, 1.0);
	return u.sky_vp * world;
}
`

const plmAccumWGSL = `
struct PLMAccumUniform {
	model: mat4x4<f32>,
	normal_mat: mat4x4<f32>,
	light_vp: mat4x4<f32>,
	sky_vp: mat4x4<f32>,
	uv_transform: vec4<f32>,   // xy=scale, zw=offset
	light_dir_int: vec4<f32>,  // xyz=jittered_to_light, w=light_intensity
	light_color: vec4<f32>,    // rgb=light_color, w=shadow_bias
	sky_dir_int: vec4<f32>,    // xyz=jittered_sky_dir, w=sky_intensity
	sky_rad_bias: vec4<f32>,   // rgb=sky_radiance_for_sample, w=normal_bias
	ambient_blend: vec4<f32>,  // rgb=ambient_color, w=blend_weight (1/(N+1))
	bounce_params: vec4<f32>,  // x=bounce_intensity, y=vpl_count, z=scene_area_scale, w=sample_seed_and_revz_sign
}

@group(0) @binding(0) var<uniform> u: PLMAccumUniform;

@group(1) @binding(0) var prev_accum_tex: texture_2d<f32>;
@group(1) @binding(1) var rsm_depth_tex: texture_depth_2d;
@group(1) @binding(2) var sky_depth_tex: texture_depth_2d;
@group(1) @binding(3) var rsm_flux_tex: texture_2d<f32>;
@group(1) @binding(4) var rsm_pos_tex: texture_2d<f32>;
@group(1) @binding(5) var rsm_norm_tex: texture_2d<f32>;
@group(1) @binding(6) var nearest_samp: sampler;

struct PLMAccumIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv0: vec2<f32>,
	@location(3) uv1: vec2<f32>,
}

struct PLMAccumOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world_pos: vec3<f32>,
	@location(1) world_norm: vec3<f32>,
	@location(2) lm_uv: vec2<f32>,
}

@vertex
fn vs_plm_accum(in: PLMAccumIn) -> PLMAccumOut {
	var out: PLMAccumOut;
	let world = u.model * vec4<f32>(in.pos, 1.0);
	let uv2 = in.uv1 * u.uv_transform.xy + u.uv_transform.zw;
	// Map UV2 [0,1]x[0,1] into WGSL NDC [-1,1]x[1,-1] (flipping Y so top-left is UV (0,0)).
	out.clip = vec4<f32>(uv2.x * 2.0 - 1.0, 1.0 - uv2.y * 2.0, 0.0, 1.0);
	out.world_pos = world.xyz;
	out.world_norm = (u.normal_mat * vec4<f32>(in.normal, 0.0)).xyz;
	out.lm_uv = uv2;
	return out;
}

// Sample module-scope depth textures directly rather than via a texture_depth_2d helper parameter
// to work around NSGo's software GPU VM handle-parameter lookup bug (https://github.com/nsgo-dev/nsgo/issues/5335).
fn plm_rsm_shadow_vis(vp: mat4x4<f32>, world_pos: vec3<f32>, bias: f32, is_rev: bool) -> f32 {
	let clip = vp * vec4<f32>(world_pos, 1.0);
	if (abs(clip.w) < 1e-6) {
		return 1.0;
	}
	let ndc = clip.xyz / clip.w;
	let suv = vec2<f32>(ndc.x * 0.5 + 0.5, 0.5 - ndc.y * 0.5);
	if (suv.x < 0.0 || suv.x > 1.0 || suv.y < 0.0 || suv.y > 1.0 || ndc.z < 0.0 || ndc.z > 1.0) {
		return 1.0;
	}
	let sd = textureSampleLevel(rsm_depth_tex, nearest_samp, suv, 0);
	if (is_rev) {
		return select(0.0, 1.0, ndc.z >= sd - bias);
	}
	return select(0.0, 1.0, ndc.z <= sd + bias);
}

fn plm_sky_shadow_vis(vp: mat4x4<f32>, world_pos: vec3<f32>, bias: f32, is_rev: bool) -> f32 {
	let clip = vp * vec4<f32>(world_pos, 1.0);
	if (abs(clip.w) < 1e-6) {
		return 1.0;
	}
	let ndc = clip.xyz / clip.w;
	let suv = vec2<f32>(ndc.x * 0.5 + 0.5, 0.5 - ndc.y * 0.5);
	if (suv.x < 0.0 || suv.x > 1.0 || suv.y < 0.0 || suv.y > 1.0 || ndc.z < 0.0 || ndc.z > 1.0) {
		return 1.0;
	}
	let sd = textureSampleLevel(sky_depth_tex, nearest_samp, suv, 0);
	if (is_rev) {
		return select(0.0, 1.0, ndc.z >= sd - bias);
	}
	return select(0.0, 1.0, ndc.z <= sd + bias);
}

fn plm_hash(p: vec2<f32>) -> f32 {
	return fract(52.9829189 * fract(dot(p, vec2<f32>(0.06711056, 0.00583715))));
}

@fragment
fn fs_plm_accum(in: PLMAccumOut) -> @location(0) vec4<f32> {
	var n = vec3<f32>(0.0, 1.0, 0.0);
	let n_len2 = dot(in.world_norm, in.world_norm);
	if (n_len2 > 1e-12) {
		n = in.world_norm / sqrt(n_len2);
	}

	let seed_signed = u.bounce_params.w;
	let is_rev = seed_signed < 0.0;
	let sample_seed = abs(seed_signed);
	let shadow_bias = u.light_color.w;
	let normal_bias = u.sky_rad_bias.w;
	let p_biased = in.world_pos + n * normal_bias;

	// 1. Soft-shadowed direct directional light sample.
	var direct = vec3<f32>(0.0, 0.0, 0.0);
	if (u.light_dir_int.w > 0.0) {
		let ndotl = max(dot(n, u.light_dir_int.xyz), 0.0);
		if (ndotl > 0.0) {
			let vis = plm_rsm_shadow_vis(u.light_vp, p_biased, shadow_bias, is_rev);
			direct = u.light_color.rgb * (u.light_dir_int.w * ndotl * vis);
		}
	}

	// 2. Soft sky / ground hemisphere ambient occlusion sample.
	var sky = vec3<f32>(0.0, 0.0, 0.0);
	if (u.sky_dir_int.w > 0.0) {
		let ndoth = max(dot(n, u.sky_dir_int.xyz), 0.0);
		if (ndoth > 0.0) {
			let vis_sky = plm_sky_shadow_vis(u.sky_vp, p_biased, shadow_bias, is_rev);
			// Uniform upper-hemisphere estimator: 2 * L(H) * max(dot(N, H), 0) * vis.
			sky = u.sky_rad_bias.rgb * (2.0 * ndoth * vis_sky);
		}
	}

	// 3. Multi-bounce indirect illumination via jittered RSM VPL taps.
	var bounce = vec3<f32>(0.0, 0.0, 0.0);
	let bounce_int = u.bounce_params.x;
	let vpl_count = i32(u.bounce_params.y + 0.5);
	if (bounce_int > 0.0 && vpl_count > 0) {
		let area_scale = u.bounce_params.z;
		let falloff_bias2 = max(area_scale * 0.025, 0.08);
		let tex_h = plm_hash(in.clip.xy);
		var vpl_sum = vec3<f32>(0.0, 0.0, 0.0);
		for (var k: i32 = 0; k < 16; k = k + 1) {
			if (k >= vpl_count) {
				break;
			}
			let fk = f32(k);
			// Low-discrepancy R2-like lattice rotated by sample index + texel hash.
			let su = fract(0.75487766 * (fk + sample_seed * 17.0) + tex_h);
			let sv = fract(0.56984029 * (fk + sample_seed * 17.0) + fract(tex_h * 5.73));
			let rsm_uv = clamp(vec2<f32>(su, sv), vec2<f32>(0.01, 0.01), vec2<f32>(0.99, 0.99));
			let q_sample = textureSampleLevel(rsm_pos_tex, nearest_samp, rsm_uv, 0.0);
			if (q_sample.a < 0.5) {
				continue;
			}
			let d = q_sample.xyz - in.world_pos;
			let dist2 = dot(d, d);
			if (dist2 < 1e-4) {
				continue;
			}
			let dir = d / sqrt(dist2);
			let cos_r = max(dot(n, dir), 0.0);
			if (cos_r <= 0.0) {
				continue;
			}
			let nq = textureSampleLevel(rsm_norm_tex, nearest_samp, rsm_uv, 0.0).rgb;
			let cos_s = max(dot(nq, -dir), 0.0);
			if (cos_s <= 0.0) {
				continue;
			}
			let flux = textureSampleLevel(rsm_flux_tex, nearest_samp, rsm_uv, 0.0).rgb;
			let ff = min((cos_r * cos_s * area_scale) / (3.14159265 * (dist2 + falloff_bias2)), 2.5);
			vpl_sum = vpl_sum + flux * ff;
		}
		bounce = (vpl_sum / max(f32(vpl_count), 1.0)) * bounce_int;
	}

	let sample_irr = direct + sky + bounce + u.ambient_blend.rgb;
	let blend_w = clamp(u.ambient_blend.w, 0.0, 1.0);
	let prev = textureSampleLevel(prev_accum_tex, nearest_samp, in.lm_uv, 0.0);
	var out_rgb = sample_irr;
	if (blend_w < 0.9999 && prev.a > 0.5) {
		out_rgb = mix(prev.rgb, sample_irr, blend_w);
	}
	return vec4<f32>(out_rgb, 1.0);
}
`

const plmDilateWGSL = ssgiFullscreenVertexWGSL + `
struct PLMDilateUniform {
	texel: vec4<f32>, // x=1/w, y=1/h, z=0, w=0
}

@group(0) @binding(0) var<uniform> u: PLMDilateUniform;
@group(1) @binding(0) var src_tex: texture_2d<f32>;
@group(1) @binding(1) var nearest_samp: sampler;

@fragment
fn fs_plm_dilate(in: SSGIFsOut) -> @location(0) vec4<f32> {
	let center = textureSampleLevel(src_tex, nearest_samp, in.uv, 0.0);
	if (center.a >= 0.5) {
		return center;
	}
	let tx = u.texel.x;
	let ty = u.texel.y;
	var sum = vec3<f32>(0.0, 0.0, 0.0);
	var cnt: f32 = 0.0;
	for (var dy: i32 = -1; dy <= 1; dy = dy + 1) {
		for (var dx: i32 = -1; dx <= 1; dx = dx + 1) {
			if (dx == 0 && dy == 0) {
				continue;
			}
			let suv = clamp(in.uv + vec2<f32>(f32(dx) * tx, f32(dy) * ty), vec2<f32>(0.0, 0.0), vec2<f32>(1.0, 1.0));
			let s = textureSampleLevel(src_tex, nearest_samp, suv, 0.0);
			if (s.a >= 0.5) {
				sum = sum + s.rgb;
				cnt = cnt + 1.0;
			}
		}
	}
	if (cnt > 0.0) {
		return vec4<f32>(sum / cnt, 1.0);
	}
	return center;
}
`

type plmShaderCache struct {
	once     sync.Once
	err      error
	rsmLM    *gpu.ShaderModule
	rsmBasic *gpu.ShaderModule
	skyDepth *gpu.ShaderModule
	accum    *gpu.ShaderModule
	dilate   *gpu.ShaderModule
}

var plmShaders plmShaderCache

func getPLMShaders() (rsmLM, rsmBasic, skyDepth, accum, dilate *gpu.ShaderModule, err error) {
	plmShaders.once.Do(func() {
		var e error
		if plmShaders.rsmLM, e = gpu.CompileShader(gpu.ShaderDesc{
			Label:  "render3d.plm.rsm_lm",
			Source: plmRSMLightmapWGSL,
		}); e != nil {
			plmShaders.err = fmt.Errorf("render3d: compile progressive lightmap rsm_lm shader: %w", e)
			return
		}
		if plmShaders.rsmBasic, e = gpu.CompileShader(gpu.ShaderDesc{
			Label:  "render3d.plm.rsm_basic",
			Source: plmRSMBasicWGSL,
		}); e != nil {
			plmShaders.err = fmt.Errorf("render3d: compile progressive lightmap rsm_basic shader: %w", e)
			return
		}
		if plmShaders.skyDepth, e = gpu.CompileShader(gpu.ShaderDesc{
			Label:  "render3d.plm.sky_depth",
			Source: plmSkyDepthWGSL,
		}); e != nil {
			plmShaders.err = fmt.Errorf("render3d: compile progressive lightmap sky_depth shader: %w", e)
			return
		}
		if plmShaders.accum, e = gpu.CompileShader(gpu.ShaderDesc{
			Label:  "render3d.plm.accum",
			Source: plmAccumWGSL,
		}); e != nil {
			plmShaders.err = fmt.Errorf("render3d: compile progressive lightmap accum shader: %w", e)
			return
		}
		if plmShaders.dilate, e = gpu.CompileShader(gpu.ShaderDesc{
			Label:  "render3d.plm.dilate",
			Source: plmDilateWGSL,
		}); e != nil {
			plmShaders.err = fmt.Errorf("render3d: compile progressive lightmap dilate shader: %w", e)
			return
		}
	})
	if plmShaders.err != nil {
		return nil, nil, nil, nil, nil, plmShaders.err
	}
	return plmShaders.rsmLM, plmShaders.rsmBasic, plmShaders.skyDepth, plmShaders.accum, plmShaders.dilate, nil
}

// ProgressiveLightMapOptions configures [NewProgressiveLightMap].
type ProgressiveLightMapOptions struct {
	// Label prefixes GPU resource names in capture tools. Defaults to "render3d.progressive_lightmap".
	Label string
	// Resolution is the width and height in texels of the accumulated UV2 lightmap in [16, 2048].
	// Zero defaults to 512.
	Resolution uint32
	// ShadowResolution is the width and height in texels of the jittered shadow/RSM maps in [16, 2048].
	// Zero defaults to 512.
	ShadowResolution uint32
	// Format selects the accumulation lightmap texture format. Zero defaults to [gpu.FormatRGBA16Float].
	// Supports [gpu.FormatRGBA16Float] and [gpu.FormatRGBA32Float].
	Format gpu.TextureFormat
	// MaxSamples caps progressive accumulation samples. Once SampleCount() reaches MaxSamples
	// without scene or light changes, [ProgressiveLightMap.Step] becomes a zero-cost no-op.
	// Zero means unlimited accumulation; [DefaultProgressiveLightMapOptions] sets 64.
	MaxSamples int
	// LightSpread sets the angular jitter half-angle (in radians, [0, pi/2)) applied to the
	// directional light each frame to produce soft penumbra shadows. Zero defaults to 0.25 rad.
	LightSpread float32
	// DisableLightJitter forces zero angular spread on the directional light (sharp direct shadows)
	// even when LightSpread is 0.
	DisableLightJitter bool
	// BounceIntensity scales multi-bounce indirect irradiance from Reflective Shadow Map VPLs (>= 0).
	// Zero defaults to 0.65 unless DisableBounces is true.
	BounceIntensity float32
	// DisableBounces disables RSM multi-bounce color bleeding (direct + sky hemisphere only).
	DisableBounces bool
	// VPLSamples sets the number of jittered RSM VPL bounce taps per texel per frame in [1, 16].
	// Zero defaults to 8.
	VPLSamples int
	// DilationPasses sets the number of 8-neighbor UV-gutter seam dilation passes in [0, 4].
	// Zero disables seam dilation; [DefaultProgressiveLightMapOptions] sets 1.
	DilationPasses int
	// ShadowBias sets the depth comparison bias for shadow visibility tests (>= 0). Zero defaults to 0.002.
	ShadowBias float32
	// NormalBias offsets receiver world positions along their surface normal before shadow projection (>= 0).
	// Zero defaults to 0.02.
	NormalBias float32
	// ReversedZ configures reversed-Z depth buffers ([1, 0], clear 0.0) for shadow and RSM passes.
	ReversedZ bool
	// Retained opts GPU resources into automatic recreation across device loss.
	Retained bool
}

// DefaultProgressiveLightMapOptions returns balanced interactive defaults for [NewProgressiveLightMap].
func DefaultProgressiveLightMapOptions() ProgressiveLightMapOptions {
	return ProgressiveLightMapOptions{
		Resolution:       plmDefaultResolution,
		ShadowResolution: plmDefaultShadowRes,
		Format:           gpu.FormatRGBA16Float,
		MaxSamples:       plmDefaultMaxSamples,
		LightSpread:      plmDefaultLightSpread,
		BounceIntensity:  plmDefaultBounceInt,
		VPLSamples:       plmDefaultVPLSamples,
		DilationPasses:   plmDefaultDilation,
		ShadowBias:       plmDefaultShadowBias,
		NormalBias:       plmDefaultNormalBias,
	}
}

// Validate checks every field of o and returns an error wrapping [ErrInvalidProgressiveLightMap] on failure.
func (o ProgressiveLightMapOptions) Validate() error {
	if o.Resolution != 0 && (o.Resolution < plmMinResolution || o.Resolution > plmMaxResolution) {
		return fmt.Errorf("%w: Resolution %d must be 0 or in [%d, %d]", ErrInvalidProgressiveLightMap, o.Resolution, plmMinResolution, plmMaxResolution)
	}
	if o.ShadowResolution != 0 && (o.ShadowResolution < plmMinResolution || o.ShadowResolution > plmMaxResolution) {
		return fmt.Errorf("%w: ShadowResolution %d must be 0 or in [%d, %d]", ErrInvalidProgressiveLightMap, o.ShadowResolution, plmMinResolution, plmMaxResolution)
	}
	if o.Format != gpu.FormatUndefined && o.Format != gpu.FormatRGBA16Float && o.Format != gpu.FormatRGBA32Float {
		return fmt.Errorf("%w: Format %s must be RGBA16Float or RGBA32Float", ErrInvalidProgressiveLightMap, o.Format)
	}
	if o.MaxSamples < 0 {
		return fmt.Errorf("%w: MaxSamples %d must be >= 0", ErrInvalidProgressiveLightMap, o.MaxSamples)
	}
	if !finite(o.LightSpread) || o.LightSpread < 0 || o.LightSpread >= float32(math.Pi*0.5) {
		return fmt.Errorf("%w: LightSpread %v must be finite and in [0, pi/2)", ErrInvalidProgressiveLightMap, o.LightSpread)
	}
	if !finite(o.BounceIntensity) || o.BounceIntensity < 0 {
		return fmt.Errorf("%w: BounceIntensity %v must be finite and >= 0", ErrInvalidProgressiveLightMap, o.BounceIntensity)
	}
	if o.VPLSamples < 0 || o.VPLSamples > plmMaxVPLSamples {
		return fmt.Errorf("%w: VPLSamples %d must be in [0, %d]", ErrInvalidProgressiveLightMap, o.VPLSamples, plmMaxVPLSamples)
	}
	if o.DilationPasses < 0 || o.DilationPasses > plmMaxDilationPasses {
		return fmt.Errorf("%w: DilationPasses %d must be in [0, %d]", ErrInvalidProgressiveLightMap, o.DilationPasses, plmMaxDilationPasses)
	}
	if !finite(o.ShadowBias) || o.ShadowBias < 0 {
		return fmt.Errorf("%w: ShadowBias %v must be finite and >= 0", ErrInvalidProgressiveLightMap, o.ShadowBias)
	}
	if !finite(o.NormalBias) || o.NormalBias < 0 {
		return fmt.Errorf("%w: NormalBias %v must be finite and >= 0", ErrInvalidProgressiveLightMap, o.NormalBias)
	}
	return nil
}

func (o ProgressiveLightMapOptions) normalized() ProgressiveLightMapOptions {
	if o.Label == "" {
		o.Label = "render3d.progressive_lightmap"
	}
	if o.Resolution == 0 {
		o.Resolution = plmDefaultResolution
	}
	if o.ShadowResolution == 0 {
		o.ShadowResolution = plmDefaultShadowRes
	}
	if o.Format == gpu.FormatUndefined {
		o.Format = gpu.FormatRGBA16Float
	}
	if o.DisableLightJitter {
		o.LightSpread = 0
	} else if o.LightSpread == 0 {
		o.LightSpread = plmDefaultLightSpread
	}
	if o.DisableBounces {
		o.BounceIntensity = 0
	} else if o.BounceIntensity == 0 {
		o.BounceIntensity = plmDefaultBounceInt
	}
	if o.VPLSamples == 0 {
		o.VPLSamples = plmDefaultVPLSamples
	}
	if o.ShadowBias == 0 {
		o.ShadowBias = plmDefaultShadowBias
	}
	if o.NormalBias == 0 {
		o.NormalBias = plmDefaultNormalBias
	}
	return o
}

// ProgressiveLightConfig defines the directional/area light, sky hemisphere, and ambient
// lighting evaluated by [ProgressiveLightMap].
type ProgressiveLightConfig struct {
	// LightDirection is the world-space ray travel direction FROM the directional light
	// (matching [DirectionalLight.Direction], e.g. (0, -1, 0) shines straight down).
	// When zero or LightIntensity is 0, directional direct lighting is disabled.
	LightDirection math3d.Vec3
	// LightColor is the linear RGB color of the directional light. Zero defaults to (1, 1, 1)
	// when LightIntensity > 0.
	LightColor math3d.Vec3
	// LightIntensity scales directional irradiance (>= 0).
	LightIntensity float32
	// SkyColor is the linear RGB zenith sky irradiance (>= 0).
	SkyColor math3d.Vec3
	// GroundColor is the linear RGB nadir ground hemisphere irradiance (>= 0).
	GroundColor math3d.Vec3
	// SkyIntensity scales sky/ground hemisphere irradiance (>= 0).
	SkyIntensity float32
	// AmbientColor is an optional constant unshadowed ambient irradiance floor (>= 0).
	AmbientColor math3d.Vec3
}

// DefaultProgressiveLightConfig returns balanced sunlit-sky lighting defaults for [ProgressiveLightMap].
func DefaultProgressiveLightConfig() ProgressiveLightConfig {
	return ProgressiveLightConfig{
		LightDirection: math3d.Vec3{X: -0.45, Y: -0.82, Z: -0.35}.Norm(),
		LightColor:     math3d.Vec3{X: 1.0, Y: 0.96, Z: 0.9},
		LightIntensity: 2.0,
		SkyColor:       math3d.Vec3{X: 0.35, Y: 0.45, Z: 0.65},
		GroundColor:    math3d.Vec3{X: 0.12, Y: 0.11, Z: 0.10},
		SkyIntensity:   0.7,
	}
}

// Validate checks that every vector and scalar in c is finite and non-negative.
func (c ProgressiveLightConfig) Validate() error {
	if !finite3(c.LightDirection) {
		return fmt.Errorf("%w: LightDirection %v must be finite", ErrInvalidProgressiveLightMap, c.LightDirection)
	}
	if !finite3(c.LightColor) || c.LightColor.X < 0 || c.LightColor.Y < 0 || c.LightColor.Z < 0 {
		return fmt.Errorf("%w: LightColor %v must be finite and non-negative", ErrInvalidProgressiveLightMap, c.LightColor)
	}
	if !finite(c.LightIntensity) || c.LightIntensity < 0 {
		return fmt.Errorf("%w: LightIntensity %v must be finite and >= 0", ErrInvalidProgressiveLightMap, c.LightIntensity)
	}
	if !finite3(c.SkyColor) || c.SkyColor.X < 0 || c.SkyColor.Y < 0 || c.SkyColor.Z < 0 {
		return fmt.Errorf("%w: SkyColor %v must be finite and non-negative", ErrInvalidProgressiveLightMap, c.SkyColor)
	}
	if !finite3(c.GroundColor) || c.GroundColor.X < 0 || c.GroundColor.Y < 0 || c.GroundColor.Z < 0 {
		return fmt.Errorf("%w: GroundColor %v must be finite and non-negative", ErrInvalidProgressiveLightMap, c.GroundColor)
	}
	if !finite(c.SkyIntensity) || c.SkyIntensity < 0 {
		return fmt.Errorf("%w: SkyIntensity %v must be finite and >= 0", ErrInvalidProgressiveLightMap, c.SkyIntensity)
	}
	if !finite3(c.AmbientColor) || c.AmbientColor.X < 0 || c.AmbientColor.Y < 0 || c.AmbientColor.Z < 0 {
		return fmt.Errorf("%w: AmbientColor %v must be finite and non-negative", ErrInvalidProgressiveLightMap, c.AmbientColor)
	}
	return nil
}

// ProgressiveLightMapMesh describes one static mesh participating in progressive lightmap
// accumulation as a shadow/bounce caster and/or UV2 lightmap receiver.
type ProgressiveLightMapMesh struct {
	// LightmapMesh is a UV2-unwrapped mesh ([LightmapVertexLayout] or [ColoredLightmapVertexLayout])
	// that can both cast shadows/multi-bounce radiance and receive accumulated UV2 lightmap texels.
	LightmapMesh *GPULightmapMesh
	// Mesh is an optional standard [GPUMesh] ([MeshVertexLayout]) used as a shadow and bounce
	// caster when LightmapMesh is nil (cannot receive UV2 texels).
	Mesh *GPUMesh
	// Model transforms object space into world space. Zero defaults to identity.
	Model math3d.Mat4
	// UVTransform maps the mesh's UV1 into a sub-rectangle of the shared progressive lightmap
	// atlas (uv1 * Scale + Offset). Zero Scale defaults to {1, 1}.
	UVTransform UVTransform
	// Albedo is the linear diffuse reflectance used for multi-bounce color bleeding in the RSM
	// pass. Zero defaults to neutral grey (0.8, 0.8, 0.8) unless ZeroAlbedo is true.
	Albedo math3d.Vec3
	// ZeroAlbedo treats a zero Albedo as black (0, 0, 0) instead of defaulting to (0.8, 0.8, 0.8).
	ZeroAlbedo bool
	// Emissive is optional linear RGB self-emission radiated by this surface into multi-bounce VPLs.
	Emissive math3d.Vec3
	// NoCastShadow excludes this mesh from shadow and RSM bounce passes when true.
	NoCastShadow bool
	// NoReceive excludes this mesh from UV2 lightmap rasterization when true.
	NoReceive bool
}

func (m ProgressiveLightMapMesh) validate() error {
	if m.LightmapMesh == nil && m.Mesh == nil {
		return fmt.Errorf("%w: mesh entry requires LightmapMesh or Mesh", ErrInvalidProgressiveLightMap)
	}
	if m.LightmapMesh != nil && !m.LightmapMesh.Valid() {
		return fmt.Errorf("%w: LightmapMesh is not valid", ErrInvalidProgressiveLightMap)
	}
	if m.Mesh != nil && !m.Mesh.Valid() {
		return fmt.Errorf("%w: Mesh is not valid", ErrInvalidProgressiveLightMap)
	}
	if m.Model != (math3d.Mat4{}) && !ssgiMat4Finite(m.Model) {
		return fmt.Errorf("%w: Model contains non-finite value", ErrInvalidProgressiveLightMap)
	}
	if err := m.UVTransform.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidProgressiveLightMap, err)
	}
	if !finite3(m.Albedo) || m.Albedo.X < 0 || m.Albedo.Y < 0 || m.Albedo.Z < 0 {
		return fmt.Errorf("%w: Albedo %v must be finite and non-negative", ErrInvalidProgressiveLightMap, m.Albedo)
	}
	if !finite3(m.Emissive) || m.Emissive.X < 0 || m.Emissive.Y < 0 || m.Emissive.Z < 0 {
		return fmt.Errorf("%w: Emissive %v must be finite and non-negative", ErrInvalidProgressiveLightMap, m.Emissive)
	}
	return nil
}

type plmRetiredRing struct {
	scope   *core.Scope
	ring    *gpu.RingBuffer
	group   *gpu.BindGroup
	trackID uint64
}

// ProgressiveLightMap incrementally accumulates soft-shadowed direct lighting, hemisphere
// sky ambient occlusion, and multi-bounce Reflective Shadow Map (RSM) color bleeding into a
// ping-pong GPU UV2 lightmap texture ([gpu.FormatRGBA16Float] by default) using portable
// render passes (no compute shaders required) (#4309).
//
// Call [ProgressiveLightMap.Step] (or [ProgressiveLightMap.Accumulate]) once per frame with
// the static scene meshes; call [ProgressiveLightMap.BeginFrame] once per submitted frame to
// reset the dynamic uniform ring and flush retired buffers. Bind [ProgressiveLightMap.Texture]
// (or [ProgressiveLightMap.GPUTexture]) directly into [PBRLightmap] / [LightmapRenderer].
type ProgressiveLightMap struct {
	cx        *core.Scope
	baseScope *core.Scope
	dev       *gpu.Device
	opts      ProgressiveLightMapOptions
	light     ProgressiveLightConfig
	closed    bool

	linearSamp  *gpu.Sampler
	nearestSamp *gpu.Sampler
	tracked     trackedResourceSet

	// Ping-pong accumulation lightmaps + optional dilation ping-pong targets.
	accumTex  [2]*gpu.Texture
	dilateTex [2]*gpu.Texture
	// Shadow / Reflective Shadow Map targets.
	rsmDepth *gpu.Texture
	rsmFlux  *gpu.Texture
	rsmPos   *gpu.Texture
	rsmNorm  *gpu.Texture
	skyDepth *gpu.Texture

	uniLayout    *gpu.BindGroupLayout
	rsmTexLayout *gpu.BindGroupLayout
	accTexLayout *gpu.BindGroupLayout
	dilTexLayout *gpu.BindGroupLayout

	rsmLMPipe        *gpu.Pipeline
	rsmLMColoredPipe *gpu.Pipeline
	rsmBasicPipe     *gpu.Pipeline
	skyLMPipe        *gpu.Pipeline
	skyLMColoredPipe *gpu.Pipeline
	skyBasicPipe     *gpu.Pipeline
	accumPipe        *gpu.Pipeline
	accumColoredPipe *gpu.Pipeline
	dilatePipe       *gpu.Pipeline

	rsmTexBG   [2]*gpu.BindGroup    // reads accumTex[readIdx]
	accumTexBG [2]*gpu.BindGroup    // reads accumTex[readIdx] + rsm + sky
	dilateBG   [2][3]*gpu.BindGroup // [writeIdx][0=from accum[writeIdx], 1=from dilate[0], 2=from dilate[1]]

	ringScope      *core.Scope
	ring           *gpu.RingBuffer
	ringGroup      *gpu.BindGroup
	ringTrackID    uint64
	ringStride     uint64
	ringCap        int
	ringUsedInCall int
	retiredRings   []plmRetiredRing

	sampleCount   int
	accumIdx      int // index of latest valid accumTex (0 or 1)
	outputTex     *gpu.Texture
	gpuTexWrapper GPUTexture
	hasSceneHash  bool
	lastSceneHash uint64

	rsmAtt     [3]gpu.ColorAttachment
	rsmDS      gpu.DepthStencilAttachment
	skyDS      gpu.DepthStencilAttachment
	singleAtt  [1]gpu.ColorAttachment
	dynOff     [1]uint32
	uniScratch [plmMaxUniformSize]byte

	rsmLabel    string
	skyLabel    string
	accumLabel  string
	dilateLabel string
	outputLabel string
}

// NewProgressiveLightMap creates a scope-owned [ProgressiveLightMap] on dev with
// [DefaultProgressiveLightConfig] initial lighting.
func NewProgressiveLightMap(cx *core.Scope, dev *gpu.Device, opts ProgressiveLightMapOptions) (*ProgressiveLightMap, error) {
	if err := opts.Validate(); err != nil {
		return nil, err
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidProgressiveLightMap)
	}
	rsmLMMod, rsmBasicMod, skyMod, accumMod, dilateMod, err := getPLMShaders()
	if err != nil {
		return nil, err
	}

	opts = opts.normalized()
	align := uint64(dev.Limits().MinUniformBufferAlignment)
	if align < 256 {
		align = 256
	}
	stride := ((plmMaxUniformSize + align - 1) / align) * align

	baseScope := ssgiChildScope(cx)
	p := &ProgressiveLightMap{
		cx:          cx,
		baseScope:   baseScope,
		dev:         dev,
		opts:        opts,
		light:       DefaultProgressiveLightConfig(),
		ringStride:  stride,
		rsmLabel:    opts.Label + ".rsm",
		skyLabel:    opts.Label + ".sky_depth",
		accumLabel:  opts.Label + ".accum",
		dilateLabel: opts.Label + ".dilate",
		outputLabel: opts.Label + ".output",
	}

	depthCompare := gpu.CompareLess
	if opts.ReversedZ {
		depthCompare = gpu.CompareGreater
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

		makeTex := func(suffix string, w, h uint32, format gpu.TextureFormat) (*gpu.Texture, error) {
			tex, err := dev.CreateTexture(baseScope, gpu.TextureDesc{
				Label:     opts.Label + "." + suffix,
				Width:     w,
				Height:    h,
				MipLevels: 1,
				Format:    format,
				Usage:     gpu.TextureRenderAttachment | gpu.TextureSampled | gpu.TextureCopySrc,
				Retained:  opts.Retained,
			})
			if err != nil {
				return nil, err
			}
			p.tracked.add(baseScope, GPUResource{
				Label:  opts.Label + "." + suffix,
				Kind:   GPUResourceTexture,
				Bytes:  format.ByteSize(w, h),
				Format: format.String(),
				Owner:  plmResourceOwner,
			})
			return tex, nil
		}

		res := opts.Resolution
		sres := opts.ShadowResolution
		for i := range 2 {
			if p.accumTex[i], initErr = makeTex(fmt.Sprintf("accum_%d", i), res, res, opts.Format); initErr != nil {
				return
			}
			if opts.DilationPasses > 0 {
				if p.dilateTex[i], initErr = makeTex(fmt.Sprintf("dilate_%d", i), res, res, opts.Format); initErr != nil {
					return
				}
			}
		}

		if p.rsmDepth, initErr = makeTex("rsm_depth", sres, sres, gpu.FormatDepth32Float); initErr != nil {
			return
		}
		if p.rsmFlux, initErr = makeTex("rsm_flux", sres, sres, gpu.FormatRGBA16Float); initErr != nil {
			return
		}
		if p.rsmPos, initErr = makeTex("rsm_pos", sres, sres, gpu.FormatRGBA16Float); initErr != nil {
			return
		}
		if p.rsmNorm, initErr = makeTex("rsm_norm", sres, sres, gpu.FormatRGBA16Float); initErr != nil {
			return
		}
		if p.skyDepth, initErr = makeTex("sky_depth", sres, sres, gpu.FormatDepth32Float); initErr != nil {
			return
		}

		if p.uniLayout, initErr = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label: opts.Label + ".uni_layout",
			Entries: []gpu.BindGroupLayoutEntry{{
				Binding:          0,
				Visibility:       gpu.StageVertex | gpu.StageFragment,
				Type:             gpu.BindingUniform,
				HasDynamicOffset: true,
			}},
		}); initErr != nil {
			return
		}
		if p.rsmTexLayout, initErr = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label: opts.Label + ".rsm_tex_layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
		}); initErr != nil {
			return
		}
		if p.accTexLayout, initErr = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label: opts.Label + ".accum_tex_layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 5, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 6, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
		}); initErr != nil {
			return
		}
		if p.dilTexLayout, initErr = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label: opts.Label + ".dilate_tex_layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
		}); initErr != nil {
			return
		}

		// Vertex buffer layouts for 40-byte lightmap, 56-byte colored lightmap, and 32-byte basic meshes.
		lmLayout := LightmapVertexLayout()
		lmColoredLayout := gpu.VertexBufferLayout{
			Stride:     ColoredLightmapVertexStride,
			StepMode:   gpu.StepVertex,
			Attributes: lmLayout.Attributes,
		}
		basicLayout := MeshVertexLayout()

		posOnlyLM := gpu.VertexBufferLayout{
			Stride:     LightmapVertexStride,
			StepMode:   gpu.StepVertex,
			Attributes: []gpu.VertexAttribute{{Format: gpu.VertexFloat32x3, Offset: LightmapPositionOffset, Location: 0}},
		}
		posOnlyLMColored := gpu.VertexBufferLayout{
			Stride:     ColoredLightmapVertexStride,
			StepMode:   gpu.StepVertex,
			Attributes: []gpu.VertexAttribute{{Format: gpu.VertexFloat32x3, Offset: LightmapPositionOffset, Location: 0}},
		}
		posOnlyBasic := gpu.VertexBufferLayout{
			Stride:     MeshVertexStride,
			StepMode:   gpu.StepVertex,
			Attributes: []gpu.VertexAttribute{{Format: gpu.VertexFloat32x3, Offset: 0, Location: 0}},
		}

		rsmTargets := []gpu.ColorTargetState{
			{Format: gpu.FormatRGBA16Float, WriteMask: gpu.ColorWriteAll},
			{Format: gpu.FormatRGBA16Float, WriteMask: gpu.ColorWriteAll},
			{Format: gpu.FormatRGBA16Float, WriteMask: gpu.ColorWriteAll},
		}
		rsmDS := &gpu.DepthStencilState{
			Format:       gpu.FormatDepth32Float,
			DepthWrite:   true,
			DepthCompare: depthCompare,
		}

		if p.rsmLMPipe, initErr = dev.CreatePipeline(baseScope, gpu.PipelineDesc{
			Label:         opts.Label + ".rsm_lm_pipe",
			Vertex:        gpu.ShaderStage{Module: rsmLMMod, EntryPoint: "vs_plm_rsm_lm"},
			Fragment:      gpu.ShaderStage{Module: rsmLMMod, EntryPoint: "fs_plm_rsm"},
			Layouts:       []*gpu.BindGroupLayout{p.uniLayout, p.rsmTexLayout},
			VertexBuffers: []gpu.VertexBufferLayout{lmLayout},
			Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
			Targets:       rsmTargets,
			DepthStencil:  rsmDS,
			Retained:      opts.Retained,
		}); initErr != nil {
			return
		}
		if p.rsmLMColoredPipe, initErr = dev.CreatePipeline(baseScope, gpu.PipelineDesc{
			Label:         opts.Label + ".rsm_lm_colored_pipe",
			Vertex:        gpu.ShaderStage{Module: rsmLMMod, EntryPoint: "vs_plm_rsm_lm"},
			Fragment:      gpu.ShaderStage{Module: rsmLMMod, EntryPoint: "fs_plm_rsm"},
			Layouts:       []*gpu.BindGroupLayout{p.uniLayout, p.rsmTexLayout},
			VertexBuffers: []gpu.VertexBufferLayout{lmColoredLayout},
			Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
			Targets:       rsmTargets,
			DepthStencil:  rsmDS,
			Retained:      opts.Retained,
		}); initErr != nil {
			return
		}
		if p.rsmBasicPipe, initErr = dev.CreatePipeline(baseScope, gpu.PipelineDesc{
			Label:         opts.Label + ".rsm_basic_pipe",
			Vertex:        gpu.ShaderStage{Module: rsmBasicMod, EntryPoint: "vs_plm_rsm_basic"},
			Fragment:      gpu.ShaderStage{Module: rsmBasicMod, EntryPoint: "fs_plm_rsm"},
			Layouts:       []*gpu.BindGroupLayout{p.uniLayout, p.rsmTexLayout},
			VertexBuffers: []gpu.VertexBufferLayout{basicLayout},
			Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
			Targets:       rsmTargets,
			DepthStencil:  rsmDS,
			Retained:      opts.Retained,
		}); initErr != nil {
			return
		}

		if p.skyLMPipe, initErr = dev.CreatePipeline(baseScope, gpu.PipelineDesc{
			Label:         opts.Label + ".sky_lm_pipe",
			Vertex:        gpu.ShaderStage{Module: skyMod, EntryPoint: "vs_plm_sky_depth"},
			Layouts:       []*gpu.BindGroupLayout{p.uniLayout},
			VertexBuffers: []gpu.VertexBufferLayout{posOnlyLM},
			Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
			DepthStencil:  rsmDS,
			Retained:      opts.Retained,
		}); initErr != nil {
			return
		}
		if p.skyLMColoredPipe, initErr = dev.CreatePipeline(baseScope, gpu.PipelineDesc{
			Label:         opts.Label + ".sky_lm_colored_pipe",
			Vertex:        gpu.ShaderStage{Module: skyMod, EntryPoint: "vs_plm_sky_depth"},
			Layouts:       []*gpu.BindGroupLayout{p.uniLayout},
			VertexBuffers: []gpu.VertexBufferLayout{posOnlyLMColored},
			Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
			DepthStencil:  rsmDS,
			Retained:      opts.Retained,
		}); initErr != nil {
			return
		}
		if p.skyBasicPipe, initErr = dev.CreatePipeline(baseScope, gpu.PipelineDesc{
			Label:         opts.Label + ".sky_basic_pipe",
			Vertex:        gpu.ShaderStage{Module: skyMod, EntryPoint: "vs_plm_sky_depth"},
			Layouts:       []*gpu.BindGroupLayout{p.uniLayout},
			VertexBuffers: []gpu.VertexBufferLayout{posOnlyBasic},
			Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
			DepthStencil:  rsmDS,
			Retained:      opts.Retained,
		}); initErr != nil {
			return
		}

		if p.accumPipe, initErr = dev.CreatePipeline(baseScope, gpu.PipelineDesc{
			Label:         opts.Label + ".accum_pipe",
			Vertex:        gpu.ShaderStage{Module: accumMod, EntryPoint: "vs_plm_accum"},
			Fragment:      gpu.ShaderStage{Module: accumMod, EntryPoint: "fs_plm_accum"},
			Layouts:       []*gpu.BindGroupLayout{p.uniLayout, p.accTexLayout},
			VertexBuffers: []gpu.VertexBufferLayout{lmLayout},
			Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
			Targets:       []gpu.ColorTargetState{{Format: opts.Format, WriteMask: gpu.ColorWriteAll}},
			Retained:      opts.Retained,
		}); initErr != nil {
			return
		}
		if p.accumColoredPipe, initErr = dev.CreatePipeline(baseScope, gpu.PipelineDesc{
			Label:         opts.Label + ".accum_colored_pipe",
			Vertex:        gpu.ShaderStage{Module: accumMod, EntryPoint: "vs_plm_accum"},
			Fragment:      gpu.ShaderStage{Module: accumMod, EntryPoint: "fs_plm_accum"},
			Layouts:       []*gpu.BindGroupLayout{p.uniLayout, p.accTexLayout},
			VertexBuffers: []gpu.VertexBufferLayout{lmColoredLayout},
			Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
			Targets:       []gpu.ColorTargetState{{Format: opts.Format, WriteMask: gpu.ColorWriteAll}},
			Retained:      opts.Retained,
		}); initErr != nil {
			return
		}

		if opts.DilationPasses > 0 {
			if p.dilatePipe, initErr = dev.CreatePipeline(baseScope, gpu.PipelineDesc{
				Label:     opts.Label + ".dilate_pipe",
				Vertex:    gpu.ShaderStage{Module: dilateMod, EntryPoint: "vs_ssgi_fs"},
				Fragment:  gpu.ShaderStage{Module: dilateMod, EntryPoint: "fs_plm_dilate"},
				Layouts:   []*gpu.BindGroupLayout{p.uniLayout, p.dilTexLayout},
				Primitive: gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
				Targets:   []gpu.ColorTargetState{{Format: opts.Format, WriteMask: gpu.ColorWriteAll}},
				Retained:  opts.Retained,
			}); initErr != nil {
				return
			}
		}

		// Pre-create all internal ping-pong bind groups (zero per-frame allocations).
		for readIdx := range 2 {
			if p.rsmTexBG[readIdx], initErr = dev.CreateBindGroupDesc(baseScope, gpu.BindGroupDesc{
				Label:  fmt.Sprintf("%s.rsm_tex_bg_%d", opts.Label, readIdx),
				Layout: p.rsmTexLayout,
				Entries: []gpu.BindGroupEntry{
					{Binding: 0, Texture: p.accumTex[readIdx]},
					{Binding: 1, Sampler: p.linearSamp},
				},
			}); initErr != nil {
				return
			}
			if p.accumTexBG[readIdx], initErr = dev.CreateBindGroupDesc(baseScope, gpu.BindGroupDesc{
				Label:  fmt.Sprintf("%s.accum_tex_bg_%d", opts.Label, readIdx),
				Layout: p.accTexLayout,
				Entries: []gpu.BindGroupEntry{
					{Binding: 0, Texture: p.accumTex[readIdx]},
					{Binding: 1, Texture: p.rsmDepth},
					{Binding: 2, Texture: p.skyDepth},
					{Binding: 3, Texture: p.rsmFlux},
					{Binding: 4, Texture: p.rsmPos},
					{Binding: 5, Texture: p.rsmNorm},
					{Binding: 6, Sampler: p.nearestSamp},
				},
			}); initErr != nil {
				return
			}
		}
		if opts.DilationPasses > 0 {
			for wIdx := range 2 {
				sources := [3]*gpu.Texture{p.accumTex[wIdx], p.dilateTex[0], p.dilateTex[1]}
				for k := range 3 {
					if p.dilateBG[wIdx][k], initErr = dev.CreateBindGroupDesc(baseScope, gpu.BindGroupDesc{
						Label:  fmt.Sprintf("%s.dilate_bg_%d_%d", opts.Label, wIdx, k),
						Layout: p.dilTexLayout,
						Entries: []gpu.BindGroupEntry{
							{Binding: 0, Texture: sources[k]},
							{Binding: 1, Sampler: p.nearestSamp},
						},
					}); initErr != nil {
						return
					}
				}
			}
		}
	})
	if initErr != nil {
		_ = p.Close()
		return nil, initErr
	}

	if err := p.allocateRing(plmInitialRingCap); err != nil {
		_ = p.Close()
		return nil, err
	}
	p.setOutputTex(p.accumTex[0])
	return p, nil
}

func (p *ProgressiveLightMap) setOutputTex(tex *gpu.Texture) {
	p.outputTex = tex
	if tex != nil {
		p.gpuTexWrapper = GPUTexture{
			tex:       tex,
			width:     p.opts.Resolution,
			height:    p.opts.Resolution,
			mipLevels: 1,
			layers:    1,
			format:    p.opts.Format,
			label:     p.outputLabel,
			nonOwning: true,
		}
	} else {
		p.gpuTexWrapper = GPUTexture{}
	}
}

func (p *ProgressiveLightMap) allocateRing(capacity int) error {
	slotSize := uint64(capacity) * p.ringStride
	ringScope := ssgiChildScope(p.baseScope)
	var ring *gpu.RingBuffer
	var grp *gpu.BindGroup
	var trackID uint64
	var err error
	ssgiRunInScope(ringScope, func() {
		ring, err = p.dev.CreateRingBuffer(ringScope, gpu.RingBufferDesc{
			Label:     p.opts.Label + ".uniform_ring",
			SlotSize:  slotSize,
			Usage:     gpu.UsageUniform,
			Alignment: p.ringStride,
			Retained:  p.opts.Retained,
		})
		if err != nil {
			return
		}
		grp, err = p.dev.CreateBindGroupDesc(ringScope, gpu.BindGroupDesc{
			Label:  p.opts.Label + ".uniform_ring.bg",
			Layout: p.uniLayout,
			Entries: []gpu.BindGroupEntry{{
				Binding: 0,
				Buffer:  ring.Buffer(),
				Offset:  0,
				Size:    plmMaxUniformSize,
			}},
		})
		if err != nil {
			_ = ring.Close()
			ring = nil
			return
		}
		trackID = trackGPUResource(ringScope, GPUResource{
			Label: p.opts.Label + ".uniform_ring",
			Kind:  GPUResourceBuffer,
			Bytes: ring.TotalSize(),
			Owner: plmResourceOwner,
		})
	})
	if err != nil {
		disposeScope(ringScope)
		return err
	}
	if p.ring != nil {
		p.retiredRings = append(p.retiredRings, plmRetiredRing{
			scope:   p.ringScope,
			ring:    p.ring,
			group:   p.ringGroup,
			trackID: p.ringTrackID,
		})
	}
	p.ringScope = ringScope
	p.ring = ring
	p.ringGroup = grp
	p.ringTrackID = trackID
	p.ringCap = capacity
	return nil
}

func (p *ProgressiveLightMap) writeUniformSlot(data []byte) (uint32, error) {
	if p.ring == nil || p.ring.Remaining() < p.ringStride {
		nextCap := p.ringCap
		if nextCap < plmInitialRingCap {
			nextCap = plmInitialRingCap
		} else if p.ringUsedInCall >= nextCap {
			nextCap *= 2
		}
		if err := p.allocateRing(nextCap); err != nil {
			return 0, err
		}
	}
	_, off, err := p.ring.Write(data)
	if err != nil {
		nextCap := max(p.ringCap*2, plmInitialRingCap)
		if gerr := p.allocateRing(nextCap); gerr != nil {
			return 0, gerr
		}
		_, off, err = p.ring.Write(data)
		if err != nil {
			return 0, err
		}
	}
	p.ringUsedInCall++
	return off, nil
}

// Options returns the normalized [ProgressiveLightMapOptions].
func (p *ProgressiveLightMap) Options() ProgressiveLightMapOptions {
	if p == nil {
		return ProgressiveLightMapOptions{}
	}
	return p.opts
}

// Light returns the active [ProgressiveLightConfig].
func (p *ProgressiveLightMap) Light() ProgressiveLightConfig {
	if p == nil {
		return ProgressiveLightConfig{}
	}
	return p.light
}

// SetLight validates and updates the lighting configuration, automatically calling [ProgressiveLightMap.Reset]
// whenever any lighting parameter changes.
func (p *ProgressiveLightMap) SetLight(cfg ProgressiveLightConfig) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: progressive lightmap is not valid", ErrInvalidProgressiveLightMap)
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	if cfg != p.light {
		p.light = cfg
		p.Reset()
	}
	return nil
}

// Resolution returns the lightmap width/height in texels.
func (p *ProgressiveLightMap) Resolution() uint32 {
	if p == nil {
		return 0
	}
	return p.opts.Resolution
}

// SampleCount returns the number of progressive accumulation samples integrated since creation or last [ProgressiveLightMap.Reset].
func (p *ProgressiveLightMap) SampleCount() int {
	if p == nil {
		return 0
	}
	return p.sampleCount
}

// Converged reports whether MaxSamples > 0 and SampleCount() has reached MaxSamples.
func (p *ProgressiveLightMap) Converged() bool {
	if p == nil || p.opts.MaxSamples <= 0 {
		return false
	}
	return p.sampleCount >= p.opts.MaxSamples
}

// Progress returns the normalized convergence progress in [0, 1]. When MaxSamples == 0
// (unlimited accumulation), Progress returns 0 when SampleCount() == 0 and approaches 1 asymptotically.
func (p *ProgressiveLightMap) Progress() float32 {
	if p == nil || p.sampleCount <= 0 {
		return 0
	}
	if p.opts.MaxSamples > 0 {
		if p.sampleCount >= p.opts.MaxSamples {
			return 1
		}
		return float32(p.sampleCount) / float32(p.opts.MaxSamples)
	}
	return float32(p.sampleCount) / float32(p.sampleCount+16)
}

// Texture returns the latest accumulated lightmap [*gpu.Texture] ([gpu.FormatRGBA16Float] by default),
// ready to bind into lightmap PBR shaders.
func (p *ProgressiveLightMap) Texture() *gpu.Texture {
	if p == nil || p.closed {
		return nil
	}
	return p.outputTex
}

// GPUTexture returns a non-owning [*GPUTexture] view wrapping [ProgressiveLightMap.Texture]
// so callers can assign it directly to [PBRLightmap.Lightmap] or [LightmapMaterial.Lightmap].
func (p *ProgressiveLightMap) GPUTexture() *GPUTexture {
	if p == nil || p.closed || p.outputTex == nil {
		return nil
	}
	return &p.gpuTexWrapper
}

// Valid reports whether p's GPU resources are open on a live device.
func (p *ProgressiveLightMap) Valid() bool {
	return p != nil && !p.closed &&
		p.dev != nil && !p.dev.IsLost() &&
		p.accumTex[0].Valid() && p.accumTex[1].Valid() &&
		p.rsmDepth.Valid() && p.skyDepth.Valid() &&
		p.rsmLMPipe.Valid() && p.accumPipe.Valid() &&
		p.ring != nil && p.ring.Buffer().Valid() && p.ringGroup.Valid()
}

// Reset resets progressive accumulation back to 0 samples so the next [ProgressiveLightMap.Step]
// starts a fresh running average.
func (p *ProgressiveLightMap) Reset() {
	if p == nil {
		return
	}
	p.sampleCount = 0
	p.hasSceneHash = false
}

// Invalidate is an alias for [ProgressiveLightMap.Reset].
func (p *ProgressiveLightMap) Invalidate() {
	p.Reset()
}

// BeginFrame resets the dynamic uniform ring cursor and releases any retired uniform ring
// buffers from previous frames. Call once per frame after the previous encoder submission.
func (p *ProgressiveLightMap) BeginFrame() {
	if p == nil || p.closed {
		return
	}
	p.ringUsedInCall = 0
	for i := range p.retiredRings {
		r := p.retiredRings[i]
		if r.group != nil {
			_ = r.group.Close()
		}
		if r.ring != nil {
			_ = r.ring.Close()
		}
		untrackGPUResource(r.trackID)
		disposeScope(r.scope)
	}
	p.retiredRings = p.retiredRings[:0]
}

// halton computes the radical inverse of index (1-based) in the given prime base.
func plmHalton(index, base int) float64 {
	f := 1.0
	r := 0.0
	i := index
	for i > 0 {
		f /= float64(base)
		r += f * float64(i%base)
		i /= base
	}
	return r
}

func plmBuildBasis(dir math3d.Vec3) (t, b math3d.Vec3) {
	up := math3d.Vec3{Y: 1}
	if math.Abs(float64(dir.Y)) > 0.92 {
		up = math3d.Vec3{X: 1}
	}
	t = up.Cross(dir).Norm()
	b = dir.Cross(t).Norm()
	return t, b
}

func plmJitterDirection(baseDir math3d.Vec3, spread float32, sampleIdx int) math3d.Vec3 {
	if spread <= 1e-6 {
		return baseDir
	}
	u := plmHalton(sampleIdx+1, 2)
	v := plmHalton(sampleIdx+1, 3)
	r := math.Sqrt(u) * math.Tan(float64(spread))
	theta := 2.0 * math.Pi * v
	t, b := plmBuildBasis(baseDir)
	dx := float32(r * math.Cos(theta))
	dy := float32(r * math.Sin(theta))
	jittered := baseDir.Add(t.Scale(dx)).Add(b.Scale(dy))
	if jittered.LenSq() > 1e-12 {
		return jittered.Norm()
	}
	return baseDir
}

func plmHemisphereSample(sampleIdx int) math3d.Vec3 {
	// Deterministic low-discrepancy uniform upper-hemisphere sample (y in [0.06, 0.995]).
	u := plmHalton(sampleIdx+1, 5)
	v := plmHalton(sampleIdx+1, 7)
	y := 0.06 + 0.935*u
	r := math.Sqrt(max(0.0, 1.0-y*y))
	phi := 2.0 * math.Pi * v
	return math3d.Vec3{
		X: float32(r * math.Cos(phi)),
		Y: float32(y),
		Z: float32(r * math.Sin(phi)),
	}.Norm()
}

func plmOrthoViewProj(center math3d.Vec3, radius float32, toDir math3d.Vec3, reversedZ bool) math3d.Mat4 {
	eye := center.Add(toDir.Scale(radius * 2.0))
	up := math3d.Vec3{Y: 1}
	if math.Abs(float64(toDir.Y)) > 0.95 {
		up = math3d.Vec3{Z: 1}
	}
	view := math3d.LookAt(eye, center, up)
	near := float32(0.05)
	far := radius * 4.0
	var proj math3d.Mat4
	if reversedZ {
		proj = math3d.OrthoReversedZO(-radius, radius, -radius, radius, near, far)
	} else {
		proj = math3d.Ortho(-radius, radius, -radius, radius, near, far)
	}
	return proj.Mul(view)
}

func plmFNVFloat32(h uint64, f float32) uint64 {
	if f == 0 {
		f = 0 // normalize -0 to +0
	}
	bits := uint64(math.Float32bits(f))
	h ^= bits
	h *= 1099511628211
	return h
}

func plmFNVUint64(h, v uint64) uint64 {
	h ^= v
	h *= 1099511628211
	return h
}

func (p *ProgressiveLightMap) hashScene(meshes []ProgressiveLightMapMesh) uint64 {
	const offset64 = 14695981039346656037
	h := uint64(offset64)
	// Hash light config.
	h = plmFNVFloat32(h, p.light.LightDirection.X)
	h = plmFNVFloat32(h, p.light.LightDirection.Y)
	h = plmFNVFloat32(h, p.light.LightDirection.Z)
	h = plmFNVFloat32(h, p.light.LightColor.X)
	h = plmFNVFloat32(h, p.light.LightColor.Y)
	h = plmFNVFloat32(h, p.light.LightColor.Z)
	h = plmFNVFloat32(h, p.light.LightIntensity)
	h = plmFNVFloat32(h, p.light.SkyColor.X)
	h = plmFNVFloat32(h, p.light.SkyColor.Y)
	h = plmFNVFloat32(h, p.light.SkyColor.Z)
	h = plmFNVFloat32(h, p.light.GroundColor.X)
	h = plmFNVFloat32(h, p.light.GroundColor.Y)
	h = plmFNVFloat32(h, p.light.GroundColor.Z)
	h = plmFNVFloat32(h, p.light.SkyIntensity)
	h = plmFNVFloat32(h, p.light.AmbientColor.X)
	h = plmFNVFloat32(h, p.light.AmbientColor.Y)
	h = plmFNVFloat32(h, p.light.AmbientColor.Z)

	h = plmFNVUint64(h, uint64(len(meshes)))
	for i := range meshes {
		m := &meshes[i]
		h = plmFNVUint64(h, uint64(uintptr(unsafe.Pointer(m.LightmapMesh))))
		h = plmFNVUint64(h, uint64(uintptr(unsafe.Pointer(m.Mesh))))
		for _, f := range m.Model {
			h = plmFNVFloat32(h, f)
		}
		h = plmFNVFloat32(h, m.UVTransform.Scale[0])
		h = plmFNVFloat32(h, m.UVTransform.Scale[1])
		h = plmFNVFloat32(h, m.UVTransform.Offset[0])
		h = plmFNVFloat32(h, m.UVTransform.Offset[1])
		h = plmFNVFloat32(h, m.Albedo.X)
		h = plmFNVFloat32(h, m.Albedo.Y)
		h = plmFNVFloat32(h, m.Albedo.Z)
		h = plmFNVFloat32(h, m.Emissive.X)
		h = plmFNVFloat32(h, m.Emissive.Y)
		h = plmFNVFloat32(h, m.Emissive.Z)
		var flags uint64
		if m.ZeroAlbedo {
			flags |= 1
		}
		if m.NoCastShadow {
			flags |= 2
		}
		if m.NoReceive {
			flags |= 4
		}
		h = plmFNVUint64(h, flags)
	}
	return h
}

func plmModelAndNormal(m math3d.Mat4) (model, normalMat math3d.Mat4) {
	model = m
	if model == (math3d.Mat4{}) {
		model = math3d.Mat4Identity()
	}
	normalMat = math3d.Mat4Identity()
	if nm, ok := math3d.NormalMatrix(model); ok {
		normalMat = math3d.Mat4{
			nm[0], nm[1], nm[2], 0,
			nm[3], nm[4], nm[5], 0,
			nm[6], nm[7], nm[8], 0,
			0, 0, 0, 1,
		}
	}
	return model, normalMat
}

// Accumulate is an alias for [ProgressiveLightMap.Step].
func (p *ProgressiveLightMap) Accumulate(enc RenderPassRecorder, meshes ...ProgressiveLightMapMesh) error {
	return p.Step(enc, meshes...)
}

// Step advances progressive lightmap accumulation by one deterministic jittered sample,
// recording the RSM shadow/bounce pass, sky hemisphere depth pass, UV2 accumulation pass,
// and optional UV-gutter dilation pass onto enc without calling dev.Submit.
//
// If meshes or lights differ from the previous Step, accumulation automatically resets to
// sample 0 before integrating the new frame. Once SampleCount() reaches MaxSamples without
// scene changes, Step returns nil immediately without recording any GPU passes.
func (p *ProgressiveLightMap) Step(enc RenderPassRecorder, meshes ...ProgressiveLightMapMesh) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: progressive lightmap is not valid", ErrInvalidProgressiveLightMap)
	}
	if p.dev == nil || p.dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: device is lost"}
	}
	if !p.Valid() {
		return fmt.Errorf("%w: progressive lightmap GPU resources are not valid", ErrInvalidProgressiveLightMap)
	}
	if enc == nil {
		return fmt.Errorf("%w: nil render pass recorder", ErrInvalidProgressiveLightMap)
	}
	if len(meshes) == 0 {
		return fmt.Errorf("%w: at least one mesh is required", ErrInvalidProgressiveLightMap)
	}

	bounds := math3d.AABBEmpty()
	hasReceiver := false
	for i := range meshes {
		if err := meshes[i].validate(); err != nil {
			return err
		}
		model := meshes[i].Model
		if model == (math3d.Mat4{}) {
			model = math3d.Mat4Identity()
		}
		if meshes[i].LightmapMesh != nil {
			bounds = bounds.Union(meshes[i].LightmapMesh.Bounds().Transform(model))
			if !meshes[i].NoReceive {
				hasReceiver = true
			}
		} else if meshes[i].Mesh != nil {
			bounds = bounds.Union(meshes[i].Mesh.Bounds().Transform(model))
		}
	}
	if !hasReceiver {
		return fmt.Errorf("%w: at least one UV2 LightmapMesh receiver is required", ErrInvalidProgressiveLightMap)
	}

	sceneHash := p.hashScene(meshes)
	if p.hasSceneHash && sceneHash != p.lastSceneHash {
		p.sampleCount = 0
	}
	p.lastSceneHash = sceneHash
	p.hasSceneHash = true

	if p.opts.MaxSamples > 0 && p.sampleCount >= p.opts.MaxSamples {
		return nil
	}

	center := bounds.Center()
	half := bounds.HalfExtents()
	radius := float32(math.Sqrt(float64(half.X*half.X+half.Y*half.Y+half.Z*half.Z))) * 1.15
	if radius < 0.5 {
		radius = 0.5
	}

	sampleIdx := p.sampleCount
	skyDir := plmHemisphereSample(sampleIdx)

	hasDirLight := p.light.LightIntensity > 0 && p.light.LightDirection.LenSq() > 1e-12
	var jitteredToLight math3d.Vec3
	lightColor := p.light.LightColor
	if hasDirLight {
		baseToLight := p.light.LightDirection.Neg().Norm()
		jitteredToLight = plmJitterDirection(baseToLight, p.opts.LightSpread, sampleIdx)
		if lightColor == (math3d.Vec3{}) {
			lightColor = math3d.Vec3{X: 1, Y: 1, Z: 1}
		}
	} else {
		// No directional sun: orient RSM along the jittered hemisphere sample so emissive
		// and previously bounced surfaces still populate RSM VPLs.
		jitteredToLight = skyDir
	}

	lightVP := plmOrthoViewProj(center, radius, jitteredToLight, p.opts.ReversedZ)
	skyVP := plmOrthoViewProj(center, radius, skyDir, p.opts.ReversedZ)

	readIdx := p.accumIdx
	writeIdx := 1 - readIdx
	if sampleIdx == 0 {
		writeIdx = 0
		readIdx = 1
	}

	clearDepth := float32(1.0)
	if p.opts.ReversedZ {
		clearDepth = 0.0
	}

	// Pass 1: Reflective Shadow Map (depth + flux + world pos + world normal).
	p.rsmAtt[0] = gpu.ColorAttachment{Texture: p.rsmFlux, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}
	p.rsmAtt[1] = gpu.ColorAttachment{Texture: p.rsmPos, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}
	p.rsmAtt[2] = gpu.ColorAttachment{Texture: p.rsmNorm, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}
	p.rsmDS = gpu.DepthStencilAttachment{
		Texture:      p.rsmDepth,
		DepthLoadOp:  gpu.LoadClear,
		DepthStoreOp: gpu.StoreStore,
		ClearDepth:   clearDepth,
	}

	var hasPrevLM float32
	if sampleIdx > 0 && !p.opts.DisableBounces {
		hasPrevLM = 1.0
	}
	var dirInt float32
	if hasDirLight {
		dirInt = p.light.LightIntensity
	}

	rsmPass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            p.rsmLabel,
		ColorAttachments: p.rsmAtt[:],
		DepthStencil:     &p.rsmDS,
	})
	for i := range meshes {
		m := &meshes[i]
		if m.NoCastShadow {
			continue
		}
		model, normalMat := plmModelAndNormal(m.Model)
		uvt := m.UVTransform.Normalized()
		albedo := m.Albedo
		if !m.ZeroAlbedo && albedo == (math3d.Vec3{}) {
			albedo = math3d.Vec3{X: plmDefaultCasterAlbedo, Y: plmDefaultCasterAlbedo, Z: plmDefaultCasterAlbedo}
		}
		meshHasPrev := float32(0)
		if m.LightmapMesh != nil && !m.NoReceive {
			meshHasPrev = hasPrevLM
		}

		ubuf := p.uniScratch[:plmRSMExtraUniformSize]
		ssgiPutMat4(ubuf, 0, lightVP)
		ssgiPutMat4(ubuf, 64, model)
		ssgiPutMat4(ubuf, 128, normalMat)
		ssgiPutFloat32(ubuf, 192, uvt.Scale[0])
		ssgiPutFloat32(ubuf, 196, uvt.Scale[1])
		ssgiPutFloat32(ubuf, 200, uvt.Offset[0])
		ssgiPutFloat32(ubuf, 204, uvt.Offset[1])
		ssgiPutFloat32(ubuf, 208, albedo.X)
		ssgiPutFloat32(ubuf, 212, albedo.Y)
		ssgiPutFloat32(ubuf, 216, albedo.Z)
		ssgiPutFloat32(ubuf, 220, meshHasPrev)
		ssgiPutFloat32(ubuf, 224, m.Emissive.X)
		ssgiPutFloat32(ubuf, 228, m.Emissive.Y)
		ssgiPutFloat32(ubuf, 232, m.Emissive.Z)
		ssgiPutFloat32(ubuf, 236, plmBounceFeedbackFactor)
		ssgiPutFloat32(ubuf, 240, jitteredToLight.X)
		ssgiPutFloat32(ubuf, 244, jitteredToLight.Y)
		ssgiPutFloat32(ubuf, 248, jitteredToLight.Z)
		ssgiPutFloat32(ubuf, 252, dirInt)
		ssgiPutFloat32(ubuf, 256, lightColor.X)
		ssgiPutFloat32(ubuf, 260, lightColor.Y)
		ssgiPutFloat32(ubuf, 264, lightColor.Z)
		ssgiPutFloat32(ubuf, 268, 0)

		off, err := p.writeUniformSlot(ubuf)
		if err != nil {
			rsmPass.End()
			return err
		}
		p.dynOff[0] = off
		if m.LightmapMesh != nil {
			if m.LightmapMesh.HasVertexColors() {
				rsmPass.SetPipeline(p.rsmLMColoredPipe)
			} else {
				rsmPass.SetPipeline(p.rsmLMPipe)
			}
			rsmPass.SetBindGroup(0, p.ringGroup, p.dynOff[:]...)
			rsmPass.SetBindGroup(1, p.rsmTexBG[readIdx])
			m.LightmapMesh.Draw(rsmPass)
		} else {
			rsmPass.SetPipeline(p.rsmBasicPipe)
			rsmPass.SetBindGroup(0, p.ringGroup, p.dynOff[:]...)
			rsmPass.SetBindGroup(1, p.rsmTexBG[readIdx])
			m.Mesh.Draw(rsmPass)
		}
	}
	rsmPass.End()

	// Pass 2: Jittered sky hemisphere depth pass for soft ambient occlusion.
	p.skyDS = gpu.DepthStencilAttachment{
		Texture:      p.skyDepth,
		DepthLoadOp:  gpu.LoadClear,
		DepthStoreOp: gpu.StoreStore,
		ClearDepth:   clearDepth,
	}
	skyPass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:        p.skyLabel,
		DepthStencil: &p.skyDS,
	})
	for i := range meshes {
		m := &meshes[i]
		if m.NoCastShadow {
			continue
		}
		model := m.Model
		if model == (math3d.Mat4{}) {
			model = math3d.Mat4Identity()
		}
		sbuf := p.uniScratch[:plmSkyDepthUniformSize]
		ssgiPutMat4(sbuf, 0, skyVP)
		ssgiPutMat4(sbuf, 64, model)
		off, err := p.writeUniformSlot(sbuf)
		if err != nil {
			skyPass.End()
			return err
		}
		p.dynOff[0] = off
		if m.LightmapMesh != nil {
			if m.LightmapMesh.HasVertexColors() {
				skyPass.SetPipeline(p.skyLMColoredPipe)
			} else {
				skyPass.SetPipeline(p.skyLMPipe)
			}
			skyPass.SetBindGroup(0, p.ringGroup, p.dynOff[:]...)
			m.LightmapMesh.Draw(skyPass)
		} else {
			skyPass.SetPipeline(p.skyBasicPipe)
			skyPass.SetBindGroup(0, p.ringGroup, p.dynOff[:]...)
			m.Mesh.Draw(skyPass)
		}
	}
	skyPass.End()

	// Pass 3: UV2 accumulation pass blending running average 1/(N+1).
	skyMix := math3d.Clamp(skyDir.Y*0.5+0.5, 0, 1)
	skyRad := p.light.GroundColor.Lerp(p.light.SkyColor, skyMix).Scale(p.light.SkyIntensity)
	blendWeight := float32(1.0 / float64(sampleIdx+1))
	areaScale := 4.0 * radius * radius
	seedSigned := float32(sampleIdx + 1)
	if p.opts.ReversedZ {
		seedSigned = -seedSigned
	}

	p.singleAtt[0] = gpu.ColorAttachment{
		Texture: p.accumTex[writeIdx],
		LoadOp:  gpu.LoadClear,
		StoreOp: gpu.StoreStore,
	}
	accPass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            p.accumLabel,
		ColorAttachments: p.singleAtt[:],
	})
	for i := range meshes {
		m := &meshes[i]
		if m.NoReceive || m.LightmapMesh == nil {
			continue
		}
		model, normalMat := plmModelAndNormal(m.Model)
		uvt := m.UVTransform.Normalized()

		abuf := p.uniScratch[:plmAccumUniformSize]
		ssgiPutMat4(abuf, 0, model)
		ssgiPutMat4(abuf, 64, normalMat)
		ssgiPutMat4(abuf, 128, lightVP)
		ssgiPutMat4(abuf, 192, skyVP)
		ssgiPutFloat32(abuf, 256, uvt.Scale[0])
		ssgiPutFloat32(abuf, 260, uvt.Scale[1])
		ssgiPutFloat32(abuf, 264, uvt.Offset[0])
		ssgiPutFloat32(abuf, 268, uvt.Offset[1])
		ssgiPutFloat32(abuf, 272, jitteredToLight.X)
		ssgiPutFloat32(abuf, 276, jitteredToLight.Y)
		ssgiPutFloat32(abuf, 280, jitteredToLight.Z)
		ssgiPutFloat32(abuf, 284, dirInt)
		ssgiPutFloat32(abuf, 288, lightColor.X)
		ssgiPutFloat32(abuf, 292, lightColor.Y)
		ssgiPutFloat32(abuf, 296, lightColor.Z)
		ssgiPutFloat32(abuf, 300, p.opts.ShadowBias)
		ssgiPutFloat32(abuf, 304, skyDir.X)
		ssgiPutFloat32(abuf, 308, skyDir.Y)
		ssgiPutFloat32(abuf, 312, skyDir.Z)
		ssgiPutFloat32(abuf, 316, p.light.SkyIntensity)
		ssgiPutFloat32(abuf, 320, skyRad.X)
		ssgiPutFloat32(abuf, 324, skyRad.Y)
		ssgiPutFloat32(abuf, 328, skyRad.Z)
		ssgiPutFloat32(abuf, 332, p.opts.NormalBias)
		ssgiPutFloat32(abuf, 336, p.light.AmbientColor.X)
		ssgiPutFloat32(abuf, 340, p.light.AmbientColor.Y)
		ssgiPutFloat32(abuf, 344, p.light.AmbientColor.Z)
		ssgiPutFloat32(abuf, 348, blendWeight)
		ssgiPutFloat32(abuf, 352, p.opts.BounceIntensity)
		ssgiPutFloat32(abuf, 356, float32(p.opts.VPLSamples))
		ssgiPutFloat32(abuf, 360, areaScale)
		ssgiPutFloat32(abuf, 364, seedSigned)

		off, err := p.writeUniformSlot(abuf)
		if err != nil {
			accPass.End()
			return err
		}
		if m.LightmapMesh.HasVertexColors() {
			accPass.SetPipeline(p.accumColoredPipe)
		} else {
			accPass.SetPipeline(p.accumPipe)
		}
		p.dynOff[0] = off
		accPass.SetBindGroup(0, p.ringGroup, p.dynOff[:]...)
		accPass.SetBindGroup(1, p.accumTexBG[readIdx])
		m.LightmapMesh.Draw(accPass)
	}
	accPass.End()

	// Pass 4: Optional UV-gutter seam dilation into a separate output target so accumTex keeps
	// its exact coverage mask across frames.
	outTex := p.accumTex[writeIdx]
	if p.opts.DilationPasses > 0 {
		invRes := 1.0 / float32(p.opts.Resolution)
		srcSlot := 0 // 0 = accumTex[writeIdx], 1 = dilateTex[0], 2 = dilateTex[1]
		dstIdx := 0
		for range p.opts.DilationPasses {
			dbuf := p.uniScratch[:plmDilateUniformSize]
			binary.LittleEndian.PutUint32(dbuf[0:], math.Float32bits(invRes))
			binary.LittleEndian.PutUint32(dbuf[4:], math.Float32bits(invRes))
			binary.LittleEndian.PutUint32(dbuf[8:], 0)
			binary.LittleEndian.PutUint32(dbuf[12:], 0)
			off, err := p.writeUniformSlot(dbuf)
			if err != nil {
				return err
			}
			dstTex := p.dilateTex[dstIdx]
			p.singleAtt[0] = gpu.ColorAttachment{
				Texture: dstTex,
				LoadOp:  gpu.LoadClear,
				StoreOp: gpu.StoreStore,
			}
			dPass := enc.BeginRenderPass(gpu.RenderPassDesc{
				Label:            p.dilateLabel,
				ColorAttachments: p.singleAtt[:],
			})
			dPass.SetPipeline(p.dilatePipe)
			p.dynOff[0] = off
			dPass.SetBindGroup(0, p.ringGroup, p.dynOff[:]...)
			dPass.SetBindGroup(1, p.dilateBG[writeIdx][srcSlot])
			dPass.Draw(3, 0)
			dPass.End()

			outTex = dstTex
			srcSlot = 1 + dstIdx
			dstIdx = 1 - dstIdx
		}
	}

	p.accumIdx = writeIdx
	p.sampleCount++
	p.setOutputTex(outTex)
	return nil
}

// Close releases all GPU resources and resource-registry entries owned by p.
// It is nil-safe and safe to call more than once.
func (p *ProgressiveLightMap) Close() error {
	if p == nil || p.closed {
		return nil
	}
	p.closed = true
	p.setOutputTex(nil)

	for i := range p.retiredRings {
		r := p.retiredRings[i]
		if r.group != nil {
			_ = r.group.Close()
		}
		if r.ring != nil {
			_ = r.ring.Close()
		}
		untrackGPUResource(r.trackID)
		disposeScope(r.scope)
	}
	p.retiredRings = nil

	if p.ringGroup != nil {
		_ = p.ringGroup.Close()
		p.ringGroup = nil
	}
	if p.ring != nil {
		_ = p.ring.Close()
		p.ring = nil
	}
	untrackGPUResource(p.ringTrackID)
	p.ringTrackID = 0
	disposeScope(p.ringScope)
	p.ringScope = nil

	for i := range 2 {
		if p.rsmTexBG[i] != nil {
			_ = p.rsmTexBG[i].Close()
			p.rsmTexBG[i] = nil
		}
		if p.accumTexBG[i] != nil {
			_ = p.accumTexBG[i].Close()
			p.accumTexBG[i] = nil
		}
		for k := range 3 {
			if p.dilateBG[i][k] != nil {
				_ = p.dilateBG[i][k].Close()
				p.dilateBG[i][k] = nil
			}
		}
	}

	p.tracked.release()
	err := postCloseAll(
		p.rsmLMPipe, p.rsmLMColoredPipe, p.rsmBasicPipe,
		p.skyLMPipe, p.skyLMColoredPipe, p.skyBasicPipe,
		p.accumPipe, p.accumColoredPipe, p.dilatePipe,
		p.uniLayout, p.rsmTexLayout, p.accTexLayout, p.dilTexLayout,
		p.accumTex[0], p.accumTex[1],
		p.dilateTex[0], p.dilateTex[1],
		p.rsmDepth, p.rsmFlux, p.rsmPos, p.rsmNorm, p.skyDepth,
		p.linearSamp, p.nearestSamp,
	)
	p.rsmLMPipe = nil
	p.rsmLMColoredPipe = nil
	p.rsmBasicPipe = nil
	p.skyLMPipe = nil
	p.skyLMColoredPipe = nil
	p.skyBasicPipe = nil
	p.accumPipe = nil
	p.accumColoredPipe = nil
	p.dilatePipe = nil
	p.uniLayout = nil
	p.rsmTexLayout = nil
	p.accTexLayout = nil
	p.dilTexLayout = nil
	p.accumTex = [2]*gpu.Texture{}
	p.dilateTex = [2]*gpu.Texture{}
	p.rsmDepth = nil
	p.rsmFlux = nil
	p.rsmPos = nil
	p.rsmNorm = nil
	p.skyDepth = nil
	p.linearSamp = nil
	p.nearestSamp = nil

	disposeScope(p.baseScope)
	p.baseScope = nil
	return err
}
