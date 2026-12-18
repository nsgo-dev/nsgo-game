package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// Constants for analytic local fog volume GPU rendering.
const (
	// DefaultMaxFogVolumes is the default maximum number of visible local fog volumes a [FogVolumePass] renders per frame when [FogVolumePassOptions.MaxVolumes] is zero.
	DefaultMaxFogVolumes uint32 = 64
	// MaxFogVolumes is the upper cap on [FogVolumePassOptions.MaxVolumes], preventing unbounded GPU uniform buffer allocations.
	MaxFogVolumes uint32 = 256
	// MaxFogVolumeShadowSamples is the upper cap on directional shadow-map samples taken along each fog volume ray for light shafts.
	MaxFogVolumeShadowSamples = 8

	// FogVolumeSceneUniformSize is the byte size of the per-frame scene block in [FogVolumeWGSL] (three mat4x4<f32> + four vec4<f32> = 256 bytes).
	FogVolumeSceneUniformSize = 3*64 + 4*16
	// FogVolumeUniformSize is the byte size of one per-volume uniform block in [FogVolumeWGSL] (two mat4x4<f32> + three vec4<f32> = 176 bytes).
	FogVolumeUniformSize = 2*64 + 3*16

	fogVolumeDepthModeUniformSize = 16
)

const fogVolumeCoreWGSL = `
struct FogVolumeScene {
	view_proj: mat4x4<f32>,
	inv_view_proj: mat4x4<f32>,
	shadow_view_proj: mat4x4<f32>,
	viewport_inv: vec4<f32>, // x=1/w, y=1/h, z=shadow_samples, w=shadow_bias
	ambient: vec4<f32>,      // xyz=ambient_rgb, w=shadow_strength
	dir_to_light: vec4<f32>, // xyz=to_light_unit, w=has_dir
	dir_color: vec4<f32>,    // xyz=dir_color_rgb, w=reversed_z (0 or 1)
}

struct FogVolumeDepthMode {
	flags: vec4<f32>, // x=has_scene_depth (1.0 or 0.0)
}

struct FogVolumeData {
	model: mat4x4<f32>,
	inv_model: mat4x4<f32>,
	color_density: vec4<f32>,    // xyz=linear_color, w=density
	emission_falloff: vec4<f32>, // xyz=linear_emission, w=height_falloff
	params: vec4<f32>,           // x=shape (0=box,1=ellipsoid,2=cylinder), y=edge_fade, z=anisotropy, w=height_scale
}

@group(0) @binding(0) var<uniform> fv_scene: FogVolumeScene;
@group(0) @binding(1) var fv_depth_tex: texture_depth_2d;
@group(0) @binding(2) var fv_depth_samp: sampler;
@group(0) @binding(3) var fv_shadow_map: texture_depth_2d;
@group(0) @binding(4) var fv_shadow_samp: sampler_comparison;
@group(0) @binding(5) var<uniform> fv_depth_mode: FogVolumeDepthMode;

@group(1) @binding(0) var<uniform> fv: FogVolumeData;

struct FogVolVertexIn {
	@location(0) pos: vec3<f32>,
}

struct FogVolVertexOut {
	@builtin(position) clip: vec4<f32>,
}

@vertex
fn vs_fog_volume(in: FogVolVertexIn) -> FogVolVertexOut {
	var out: FogVolVertexOut;
	var clip = fv_scene.view_proj * (fv.model * vec4<f32>(in.pos, 1.0));
	// Clamp back faces extending past the far plane onto the far plane so cameras inside large volumes never drop screen coverage.
	if (fv_scene.dir_color.w > 0.5) {
		if (clip.w > 0.0 && clip.z < clip.w * 0.0001) {
			clip.z = clip.w * 0.0001;
		}
	} else if (clip.w > 0.0 && clip.z > clip.w * 0.9999) {
		clip.z = clip.w * 0.9999;
	}
	out.clip = clip;
	return out;
}

// pow with base e instead of exp for NSGo software GPU VM compatibility (matching FogWGSL).
fn fv_exp(x: f32) -> f32 {
	return pow(2.718281828, x);
}

fn fv_phase_hg(cos_theta: f32, anisotropy: f32) -> f32 {
	let g = clamp(anisotropy, -0.95, 0.95);
	let ct = clamp(cos_theta, -1.0, 1.0);
	let g2 = g * g;
	let denom = max(1.0 + g2 - 2.0 * g * ct, 1e-4);
	return (1.0 - g2) / pow(denom, 1.5);
}

fn fv_surface_dist(shape: f32, q: vec3<f32>) -> f32 {
	if (shape < 0.5) {
		let m = max(abs(q.x), max(abs(q.y), abs(q.z)));
		return clamp(1.0 - m, 0.0, 1.0);
	}
	if (shape < 1.5) {
		return clamp(1.0 - length(q), 0.0, 1.0);
	}
	let r = sqrt(q.x * q.x + q.z * q.z);
	return clamp(1.0 - max(r, abs(q.y)), 0.0, 1.0);
}

fn fv_intersect(shape: f32, o: vec3<f32>, d: vec3<f32>) -> vec3<f32> {
	// Returns (t_enter, t_exit, hit_flag).
	let big: f32 = 1e30;
	if (shape < 0.5) {
		// Box [-1, 1]^3
		var t_min: f32 = -big;
		var t_max: f32 = big;
		if (abs(d.x) < 1e-8) {
			if (abs(o.x) > 1.0) {
				return vec3<f32>(0.0, 0.0, 0.0);
			}
		} else {
			let inv_dx = 1.0 / d.x;
			let tx0 = (-1.0 - o.x) * inv_dx;
			let tx1 = (1.0 - o.x) * inv_dx;
			t_min = max(t_min, min(tx0, tx1));
			t_max = min(t_max, max(tx0, tx1));
		}
		if (abs(d.y) < 1e-8) {
			if (abs(o.y) > 1.0) {
				return vec3<f32>(0.0, 0.0, 0.0);
			}
		} else {
			let inv_dy = 1.0 / d.y;
			let ty0 = (-1.0 - o.y) * inv_dy;
			let ty1 = (1.0 - o.y) * inv_dy;
			t_min = max(t_min, min(ty0, ty1));
			t_max = min(t_max, max(ty0, ty1));
		}
		if (abs(d.z) < 1e-8) {
			if (abs(o.z) > 1.0) {
				return vec3<f32>(0.0, 0.0, 0.0);
			}
		} else {
			let inv_dz = 1.0 / d.z;
			let tz0 = (-1.0 - o.z) * inv_dz;
			let tz1 = (1.0 - o.z) * inv_dz;
			t_min = max(t_min, min(tz0, tz1));
			t_max = min(t_max, max(tz0, tz1));
		}
		if (!(t_max > t_min)) {
			return vec3<f32>(0.0, 0.0, 0.0);
		}
		return vec3<f32>(t_min, t_max, 1.0);
	}
	if (shape < 1.5) {
		// Ellipsoid |o + d*t| <= 1
		let a = dot(d, d);
		if (!(a > 1e-12)) {
			return vec3<f32>(0.0, 0.0, 0.0);
		}
		let b = dot(o, d);
		let c = dot(o, o) - 1.0;
		let disc = b * b - a * c;
		if (!(disc > 0.0)) {
			return vec3<f32>(0.0, 0.0, 0.0);
		}
		let s = sqrt(disc);
		let t_min = (-b - s) / a;
		let t_max = (-b + s) / a;
		if (!(t_max > t_min)) {
			return vec3<f32>(0.0, 0.0, 0.0);
		}
		return vec3<f32>(t_min, t_max, 1.0);
	}
	// Cylinder x^2 + z^2 <= 1, |y| <= 1
	let a = d.x * d.x + d.z * d.z;
	let b = o.x * d.x + o.z * d.z;
	let c = o.x * o.x + o.z * o.z - 1.0;
	var t_cyl_min: f32 = -big;
	var t_cyl_max: f32 = big;
	if (!(a > 1e-12)) {
		if (c > 0.0) {
			return vec3<f32>(0.0, 0.0, 0.0);
		}
	} else {
		let disc = b * b - a * c;
		if (!(disc > 0.0)) {
			return vec3<f32>(0.0, 0.0, 0.0);
		}
		let s = sqrt(disc);
		t_cyl_min = (-b - s) / a;
		t_cyl_max = (-b + s) / a;
	}
	var t_y_min: f32 = -big;
	var t_y_max: f32 = big;
	if (abs(d.y) < 1e-8) {
		if (abs(o.y) > 1.0) {
			return vec3<f32>(0.0, 0.0, 0.0);
		}
	} else {
		let inv_dy = 1.0 / d.y;
		let ty0 = (-1.0 - o.y) * inv_dy;
		let ty1 = (1.0 - o.y) * inv_dy;
		t_y_min = min(ty0, ty1);
		t_y_max = max(ty0, ty1);
	}
	let t_min = max(t_cyl_min, t_y_min);
	let t_max = min(t_cyl_max, t_y_max);
	if (!(t_max > t_min)) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	return vec3<f32>(t_min, t_max, 1.0);
}

fn fv_sample_shadow_segment(ro: vec3<f32>, rd: vec3<f32>, t0: f32, t1: f32) -> f32 {
	let n_f = fv_scene.viewport_inv.z;
	let strength = clamp(fv_scene.ambient.w, 0.0, 1.0);
	if (n_f < 0.5 || strength <= 0.0) {
		return 1.0;
	}
	let count = i32(n_f + 0.5);
	let inv_n = 1.0 / f32(count);
	let bias = fv_scene.viewport_inv.w;
	var sum: f32 = 0.0;
	for (var i: i32 = 0; i < 8; i = i + 1) {
		if (i >= count) {
			break;
		}
		let frac = (f32(i) + 0.5) * inv_n;
		let p = ro + rd * mix(t0, t1, frac);
		let lc = fv_scene.shadow_view_proj * vec4<f32>(p, 1.0);
		if (abs(lc.w) < 1e-8) {
			sum = sum + 1.0;
			continue;
		}
		let ndc = lc.xyz / lc.w;
		let suv = vec2<f32>(ndc.x * 0.5 + 0.5, 0.5 - ndc.y * 0.5);
		if (suv.x < 0.0 || suv.x > 1.0 || suv.y < 0.0 || suv.y > 1.0 || ndc.z < 0.0 || ndc.z > 1.0) {
			sum = sum + 1.0;
			continue;
		}
		let ref_d = clamp(ndc.z - bias, 0.0, 1.0);
		let vis = textureSampleCompareLevel(fv_shadow_map, fv_shadow_samp, suv, ref_d);
		sum = sum + mix(1.0, vis, strength);
	}
	return sum * inv_n;
}

fn fv_eval_fog(clip_xy: vec2<f32>) -> vec4<f32> {
	// Returns (lit_fog_rgb_unpremultiplied, alpha) so linear and sRGB entry points share exact integration.
	let density = max(fv.color_density.w, 0.0);
	if (density <= 0.0) {
		return vec4<f32>(0.0, 0.0, 0.0, 0.0);
	}
	let uv = clip_xy * fv_scene.viewport_inv.xy;
	let ndc_xy = vec2<f32>(uv.x * 2.0 - 1.0, 1.0 - uv.y * 2.0);
	let is_rev = fv_scene.dir_color.w > 0.5;
	let p_near_h = fv_scene.inv_view_proj * vec4<f32>(ndc_xy, select(0.0, 1.0, is_rev), 1.0);
	let p_far_h = fv_scene.inv_view_proj * vec4<f32>(ndc_xy, select(1.0, 0.5, is_rev), 1.0);
	if (abs(p_near_h.w) < 1e-8 || abs(p_far_h.w) < 1e-8) {
		return vec4<f32>(0.0, 0.0, 0.0, 0.0);
	}
	let ro_world = p_near_h.xyz / p_near_h.w;
	let p_far = p_far_h.xyz / p_far_h.w;
	let ray_vec = p_far - ro_world;
	let ray_len = length(ray_vec);
	if (ray_len <= 1e-8) {
		return vec4<f32>(0.0, 0.0, 0.0, 0.0);
	}
	let rd_world = ray_vec / ray_len;

	var t_scene: f32 = 1e30;
	if (fv_depth_mode.flags.x > 0.5) {
		let d_sample = textureSampleLevel(fv_depth_tex, fv_depth_samp, uv, 0);
		if (select(d_sample < 0.99999, d_sample > 1e-7, is_rev)) {
			let p_scene_h = fv_scene.inv_view_proj * vec4<f32>(ndc_xy, d_sample, 1.0);
			if (abs(p_scene_h.w) >= 1e-8) {
				let p_scene = p_scene_h.xyz / p_scene_h.w;
				t_scene = max(dot(p_scene - ro_world, rd_world), 0.0);
			}
		}
	}

	let o = (fv.inv_model * vec4<f32>(ro_world, 1.0)).xyz * 2.0;
	let d = (fv.inv_model * vec4<f32>(rd_world, 0.0)).xyz * 2.0;
	let shape = fv.params.x;
	let hit = fv_intersect(shape, o, d);
	if (hit.z < 0.5) {
		return vec4<f32>(0.0, 0.0, 0.0, 0.0);
	}
	let t0 = max(hit.x, 0.0);
	let t1 = min(hit.y, t_scene);
	if (t1 <= t0) {
		return vec4<f32>(0.0, 0.0, 0.0, 0.0);
	}
	let seg_len = t1 - t0;

	var height_integral: f32 = 1.0;
	let falloff = max(fv.emission_falloff.w, 0.0);
	let height_scale = max(fv.params.w, 0.0);
	if (falloff > 0.0 && height_scale > 0.0) {
		let q0y = clamp(o.y + d.y * t0, -1.0, 1.0);
		let q1y = clamp(o.y + d.y * t1, -1.0, 1.0);
		let h0 = (q0y + 1.0) * 0.5 * height_scale;
		let h1 = (q1y + 1.0) * 0.5 * height_scale;
		let h_min = min(h0, h1);
		let delta = abs(h1 - h0);
		let u = falloff * delta;
		var avg_exp: f32 = 1.0;
		if (u < 0.05) {
			let u2 = u * u;
			avg_exp = 1.0 - 0.5 * u + u2 / 6.0 - (u2 * u) / 24.0;
		} else {
			avg_exp = (1.0 - fv_exp(-min(u, 80.0))) / u;
		}
		height_integral = fv_exp(clamp(-falloff * h_min, -80.0, 0.0)) * avg_exp;
	}

	var edge_factor: f32 = 1.0;
	let edge_fade = max(fv.params.y, 0.0);
	if (edge_fade > 0.0) {
		let q0 = o + d * (t0 + seg_len * 0.069431844);
		let q1 = o + d * (t0 + seg_len * 0.330009478);
		let q2 = o + d * (t0 + seg_len * 0.669990522);
		let q3 = o + d * (t0 + seg_len * 0.930568156);
		let w0 = smoothstep(0.0, edge_fade, fv_surface_dist(shape, q0));
		let w1 = smoothstep(0.0, edge_fade, fv_surface_dist(shape, q1));
		let w2 = smoothstep(0.0, edge_fade, fv_surface_dist(shape, q2));
		let w3 = smoothstep(0.0, edge_fade, fv_surface_dist(shape, q3));
		edge_factor = clamp(0.173927423 * (w0 + w3) + 0.326072577 * (w1 + w2), 0.0, 1.0);
	}

	let tau = clamp(density * seg_len * height_integral * edge_factor, 0.0, 80.0);
	let transmittance = clamp(fv_exp(-tau), 0.0, 1.0);
	let alpha = clamp(1.0 - transmittance, 0.0, 1.0);
	if (alpha <= 0.0) {
		return vec4<f32>(0.0, 0.0, 0.0, 0.0);
	}

	var light_rgb = fv_scene.ambient.xyz;
	if (fv_scene.dir_to_light.w > 0.5) {
		let cos_theta = dot(rd_world, fv_scene.dir_to_light.xyz);
		let phase = fv_phase_hg(cos_theta, fv.params.z);
		let shadow_vis = fv_sample_shadow_segment(ro_world, rd_world, t0, t1);
		light_rgb = light_rgb + fv_scene.dir_color.xyz * (phase * shadow_vis);
	}

	let fog_rgb = fv.color_density.xyz * light_rgb + fv.emission_falloff.xyz;
	return vec4<f32>(fog_rgb, alpha);
}
`

// FogVolumeWGSL is the portable fragment-only analytic local fog volume WGSL module outputting linear HDR premultiplied RGB and alpha (1 - transmittance) for compositing with [gpu.BlendPremultipliedAlpha]. It runs without compute shaders, storage buffers, or 3D textures so WebGL 2, OpenGL ES 3.0, and the software GPU renderer execute it identically.
const FogVolumeWGSL = fogVolumeCoreWGSL + `
@fragment
fn fs_fog_volume(in: FogVolVertexOut) -> @location(0) vec4<f32> {
	let r = fv_eval_fog(in.clip.xy);
	return vec4<f32>(r.rgb * r.a, r.a);
}
`

const fogVolumeSRGBWGSL = fogVolumeCoreWGSL + linearToSRGBWGSL + `
@fragment
fn fs_fog_volume(in: FogVolVertexOut) -> @location(0) vec4<f32> {
	let r = fv_eval_fog(in.clip.xy);
	return vec4<f32>(linear_to_srgb(r.rgb) * r.a, r.a);
}
`

// FogVolumePassOptions configures [NewFogVolumePass].
type FogVolumePassOptions struct {
	// Label prefixes debug labels on GPU resources; empty defaults to "render3d.fog_volumes".
	Label string
	// ColorFormat is the color target format the pass blends into. Zero defaults to [gpu.FormatRGBA16Float].
	ColorFormat gpu.TextureFormat
	// MaxVolumes caps how many visible fog volumes the pass uploads per frame. Zero defaults to [DefaultMaxFogVolumes] (64); values above [MaxFogVolumes] (256) are rejected.
	MaxVolumes uint32
	// ShadowSamples sets how many points along each fog ray sample the directional shadow map for light shafts (0 disables shadow sampling; clamped to [0, MaxFogVolumeShadowSamples]).
	ShadowSamples int
	// LinearOutput emits raw linear RGB even on non-sRGB 8-bit targets ([gpu.FormatRGBA8Unorm] / [gpu.FormatBGRA8Unorm]). Floating-point and sRGB color formats always emit linear RGB.
	LinearOutput bool
	// Retained keeps GPU buffers, samplers and pipelines alive across device loss.
	Retained bool
}

// Validate checks opts, wrapping any error with [ErrInvalidFog].
func (o FogVolumePassOptions) Validate() error {
	if o.MaxVolumes > MaxFogVolumes {
		return fmt.Errorf("%w: MaxVolumes %d exceeds limit %d", ErrInvalidFog, o.MaxVolumes, MaxFogVolumes)
	}
	if o.ShadowSamples < 0 || o.ShadowSamples > MaxFogVolumeShadowSamples {
		return fmt.Errorf("%w: ShadowSamples %d out of range [0, %d]", ErrInvalidFog, o.ShadowSamples, MaxFogVolumeShadowSamples)
	}
	if o.ColorFormat != gpu.FormatUndefined && o.ColorFormat.IsDepthStencil() {
		return fmt.Errorf("%w: ColorFormat %v must not be a depth/stencil format", ErrInvalidFog, o.ColorFormat)
	}
	return nil
}

func (o FogVolumePassOptions) effectiveMaxVolumes() uint32 {
	if o.MaxVolumes == 0 {
		return DefaultMaxFogVolumes
	}
	return o.MaxVolumes
}

func (o FogVolumePassOptions) effectiveColorFormat() gpu.TextureFormat {
	if o.ColorFormat == gpu.FormatUndefined {
		return gpu.FormatRGBA16Float
	}
	return o.ColorFormat
}

func fogVolumeUsesLinearOutput(format gpu.TextureFormat, linearOpt bool) bool {
	if linearOpt || format == gpu.FormatRGBA16Float || format.IsSRGB() {
		return true
	}
	return false
}

// FogVolumePass renders analytic [FogVolume] boxes, ellipsoids and cylinders as back faces after opaque geometry, sampling scene depth to clip each ray segment at opaque surfaces and blending premultiplied scattered radiance plus emission with [gpu.BlendPremultipliedAlpha].
//
// Create it once when the GPU device is ready, call [FogVolumePass.Prepare] (or [FogVolumePass.PrepareSlots] when sorting interleaved with transparent draws via [Queue]) each frame before the render pass, then call [FogVolumePass.Draw] inside a color-only render pass (no depth attachment so sceneDepth can be sampled safely on every backend including WebGL 2) or [FogVolumePass.Apply] to record the pass directly. Steady-state frames make zero heap allocations.
type FogVolumePass struct {
	cx              *core.Scope
	label           string
	colorFormat     gpu.TextureFormat
	linearOutput    bool
	maxVolumes      uint32
	volAlign        uint64
	densityVolAlign uint64
	shadowSamples   int
	retained        bool

	cubeVB *gpu.Buffer
	cubeIB *gpu.Buffer

	sceneBuf         *gpu.Buffer
	depthEnabledBuf  *gpu.Buffer
	depthDisabledBuf *gpu.Buffer
	volBuf           *gpu.Buffer
	dummyDepth       *gpu.Texture
	depthSamp        *gpu.Sampler
	shadowSamp       *gpu.Sampler
	sceneLayout      *gpu.BindGroupLayout
	volLayout        *gpu.BindGroupLayout
	volBG            *gpu.BindGroup
	pipe             *gpu.Pipeline

	// Lazily created density-texture ray-march pipeline variant (nil when only analytic volumes are used).
	densityVolBuf *gpu.Buffer
	densitySamp   *gpu.Sampler
	densityLayout *gpu.BindGroupLayout
	densityPipe   *gpu.Pipeline
	densityBGs    map[*gpu.Texture]*gpu.BindGroup

	cachedSceneBG   *gpu.BindGroup
	cachedDepthTex  *gpu.Texture
	cachedShadowTex *gpu.Texture
	cachedHasDepth  bool

	activeShadowTex   *gpu.Texture
	count             int
	hasAnalyticActive bool
	hasDensityActive  bool
	closed            bool

	// Reusable steady-state CPU scratch storage (0 allocs/op after warmup).
	queue          Queue
	items          []DrawItem
	sorted         []FogVolume
	sceneScratch   [FogVolumeSceneUniformSize]byte
	volScratch     []byte
	densityScratch []byte
	slotActive     []bool
	slotIsDensity  []bool
	slotDensityTex []*gpu.Texture
}

// NewFogVolumePass creates a scope-owned analytic local fog volume pass on dev.
func NewFogVolumePass(cx *core.Scope, dev *gpu.Device, opts FogVolumePassOptions) (*FogVolumePass, error) {
	if err := opts.Validate(); err != nil {
		return nil, err
	}
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}

	label := fogLabel(opts.Label, "render3d.fog_volumes")
	colorFmt := opts.effectiveColorFormat()
	maxVols := opts.effectiveMaxVolumes()
	minAlign := uint64(dev.Limits().MinUniformBufferAlignment)
	if minAlign == 0 {
		minAlign = 256
	}
	volAlign := ((uint64(FogVolumeUniformSize) + minAlign - 1) / minAlign) * minAlign
	densityVolAlign := ((uint64(FogVolumeDensityUniformSize) + minAlign - 1) / minAlign) * minAlign
	volBufSize := uint64(maxVols) * volAlign
	if lim := dev.Limits().MaxBufferSize; lim > 0 && volBufSize > lim {
		return nil, fmt.Errorf("%w: MaxVolumes %d requires %d bytes, exceeding MaxBufferSize %d", ErrInvalidFog, maxVols, volBufSize, lim)
	}

	p := &FogVolumePass{
		cx:              cx,
		label:           label,
		colorFormat:     colorFmt,
		linearOutput:    opts.LinearOutput,
		maxVolumes:      maxVols,
		volAlign:        volAlign,
		densityVolAlign: densityVolAlign,
		shadowSamples:   opts.ShadowSamples,
		retained:        opts.Retained,
		items:           make([]DrawItem, 0, maxVols),
		sorted:          make([]FogVolume, 0, maxVols),
		volScratch:      make([]byte, volBufSize),
		slotActive:      make([]bool, maxVols),
		slotIsDensity:   make([]bool, maxVols),
		slotDensityTex:  make([]*gpu.Texture, maxVols),
	}
	ok := false
	defer func() {
		if !ok {
			_ = p.Close()
		}
	}()

	var err error
	cubeVerts, cubeIndices := fogVolumeCubeGeometry()
	if p.cubeVB, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    label + ".cube.vb",
		Size:     uint64(len(cubeVerts)),
		Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
		Data:     cubeVerts,
		Retained: opts.Retained,
	}); err != nil {
		return nil, err
	}
	if p.cubeIB, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    label + ".cube.ib",
		Size:     uint64(len(cubeIndices)),
		Usage:    gpu.UsageIndex | gpu.UsageCopyDst,
		Data:     cubeIndices,
		Retained: opts.Retained,
	}); err != nil {
		return nil, err
	}
	if p.sceneBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    label + ".scene",
		Size:     FogVolumeSceneUniformSize,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Retained: opts.Retained,
	}); err != nil {
		return nil, err
	}

	var depthOnBytes, depthOffBytes [fogVolumeDepthModeUniformSize]byte
	fogPutVec4(depthOnBytes[:], [4]float32{1, 0, 0, 0})
	fogPutVec4(depthOffBytes[:], [4]float32{0, 0, 0, 0})
	if p.depthEnabledBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    label + ".depth_on",
		Size:     fogVolumeDepthModeUniformSize,
		Usage:    gpu.UsageUniform,
		Data:     depthOnBytes[:],
		Retained: opts.Retained,
	}); err != nil {
		return nil, err
	}
	if p.depthDisabledBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    label + ".depth_off",
		Size:     fogVolumeDepthModeUniformSize,
		Usage:    gpu.UsageUniform,
		Data:     depthOffBytes[:],
		Retained: opts.Retained,
	}); err != nil {
		return nil, err
	}
	if p.volBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    label + ".volumes",
		Size:     volBufSize,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Retained: opts.Retained,
	}); err != nil {
		return nil, err
	}
	if p.dummyDepth, err = dev.CreateTexture(cx, gpu.TextureDesc{
		Label:    label + ".dummy_depth",
		Width:    1,
		Height:   1,
		Format:   gpu.FormatDepth32Float,
		Usage:    gpu.TextureRenderAttachment | gpu.TextureSampled,
		Retained: opts.Retained,
	}); err != nil {
		return nil, err
	}
	if p.depthSamp, err = dev.CreateSampler(cx, gpu.SamplerDesc{
		Label:        label + ".depth_samp",
		MinFilter:    gpu.FilterNearest,
		MagFilter:    gpu.FilterNearest,
		MipmapFilter: gpu.FilterNearest,
		AddressU:     gpu.AddressClampToEdge,
		AddressV:     gpu.AddressClampToEdge,
		AddressW:     gpu.AddressClampToEdge,
		Retained:     opts.Retained,
	}); err != nil {
		return nil, err
	}
	if p.shadowSamp, err = dev.CreateSampler(cx, gpu.SamplerDesc{
		Label:        label + ".shadow_samp",
		MinFilter:    gpu.FilterNearest,
		MagFilter:    gpu.FilterNearest,
		MipmapFilter: gpu.FilterNearest,
		AddressU:     gpu.AddressClampToEdge,
		AddressV:     gpu.AddressClampToEdge,
		AddressW:     gpu.AddressClampToEdge,
		Compare:      gpu.CompareLessEqual,
		Retained:     opts.Retained,
	}); err != nil {
		return nil, err
	}

	if p.sceneLayout, err = dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
		Label: label + ".scene_layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingComparisonSampler},
			{Binding: 5, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
		},
	}); err != nil {
		return nil, err
	}
	if p.volLayout, err = dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
		Label: label + ".vol_layout",
		Entries: []gpu.BindGroupLayoutEntry{{
			Binding:          0,
			Visibility:       gpu.StageVertex | gpu.StageFragment,
			Type:             gpu.BindingUniform,
			HasDynamicOffset: true,
		}},
	}); err != nil {
		return nil, err
	}
	if p.volBG, err = dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
		Label:  label + ".vol_bg",
		Layout: p.volLayout,
		Entries: []gpu.BindGroupEntry{{
			Binding: 0,
			Buffer:  p.volBuf,
			Size:    FogVolumeUniformSize,
		}},
	}); err != nil {
		return nil, err
	}

	src := FogVolumeWGSL
	if !fogVolumeUsesLinearOutput(colorFmt, opts.LinearOutput) {
		src = fogVolumeSRGBWGSL
	}
	mod, err := compileCachedWGSL(src)
	if err != nil {
		return nil, fmt.Errorf("render3d: compile fog volume shader: %w", err)
	}
	if p.pipe, err = dev.CreatePipeline(cx, gpu.PipelineDesc{
		Label:    label + ".pipeline",
		Vertex:   gpu.ShaderStage{Module: mod, EntryPoint: "vs_fog_volume"},
		Fragment: gpu.ShaderStage{Module: mod, EntryPoint: "fs_fog_volume"},
		Layouts:  []*gpu.BindGroupLayout{p.sceneLayout, p.volLayout},
		VertexBuffers: []gpu.VertexBufferLayout{{
			Stride:   3 * 4,
			StepMode: gpu.StepVertex,
			Attributes: []gpu.VertexAttribute{{
				Location: 0,
				Offset:   0,
				Format:   gpu.VertexFloat32x3,
			}},
		}},
		Primitive: gpu.PrimitiveState{
			Topology:  gpu.TopologyTriangleList,
			FrontFace: gpu.FrontCCW,
			CullMode:  gpu.CullFront,
		},
		Targets: []gpu.ColorTargetState{{
			Format:    colorFmt,
			Blend:     gpu.BlendPremultipliedAlpha(),
			WriteMask: gpu.ColorWriteAll,
		}},
		Retained: opts.Retained,
	}); err != nil {
		return nil, err
	}

	ok = true
	return p, nil
}

// SetShadowSamples updates the number of directional shadow-map samples taken along each fog ray (clamped to [0, MaxFogVolumeShadowSamples]). Zero disables shadow sampling.
func (p *FogVolumePass) SetShadowSamples(samples int) {
	if p == nil {
		return
	}
	if samples < 0 {
		samples = 0
	} else if samples > MaxFogVolumeShadowSamples {
		samples = MaxFogVolumeShadowSamples
	}
	p.shadowSamples = samples
}

// ShadowSamples returns the configured directional shadow-map sample count.
func (p *FogVolumePass) ShadowSamples() int {
	if p == nil {
		return 0
	}
	return p.shadowSamples
}

// MaxVolumes returns the maximum number of visible volumes the pass uploads per frame.
func (p *FogVolumePass) MaxVolumes() uint32 {
	if p == nil {
		return 0
	}
	return p.maxVolumes
}

// Count returns the number of visible volumes uploaded by the most recent Prepare or PrepareSlots call.
func (p *FogVolumePass) Count() int {
	if p == nil {
		return 0
	}
	return p.count
}

// Valid reports whether p holds live GPU resources.
func (p *FogVolumePass) Valid() bool {
	return p != nil && !p.closed && p.pipe.Valid() && p.sceneBuf.Valid() && p.volBuf.Valid()
}

// HasDensityPipeline reports whether p has compiled its 3D density-texture ray-march pipeline variant.
// It remains false as long as only analytic fog volumes (or zero volumes) have been prepared.
func (p *FogVolumePass) HasDensityPipeline() bool {
	return p != nil && !p.closed && p.densityPipe != nil && p.densityPipe.Valid()
}

// Stage frustum-culls volumes against cam, sorts visible volumes back-to-front via [Queue], and encodes the scene and volume uniform blocks into internal reusable scratch storage without issuing GPU writes (0 allocs/op in steady state). When more than MaxVolumes are visible, the closest MaxVolumes volumes are kept in back-to-front order.
func (p *FogVolumePass) Stage(cam *scene3d.Camera, viewportW, viewportH float32, lights LightRig, shadow *DirectionalShadowMap, volumes []FogVolume) (int, error) {
	if p == nil || p.closed {
		return 0, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: fog volume pass is not valid"}
	}
	p.count = 0
	p.activeShadowTex = nil
	if cam == nil {
		return 0, fmt.Errorf("%w: nil camera", ErrInvalidFog)
	}
	if len(volumes) == 0 {
		return 0, nil
	}
	for i := range volumes {
		if err := volumes[i].Validate(); err != nil {
			return 0, fmt.Errorf("fog volume %d: %w", i, err)
		}
	}
	p.items = p.items[:0]
	for i := range volumes {
		v := &volumes[i]
		hasFire := v.DensityVolume != nil && v.DensityVolume.Fire != nil && len(v.DensityVolume.Fire.EmissionRamp) >= 2
		if v.Density <= 0 && !hasFire {
			continue
		}
		p.items = append(p.items, v.DrawItem(uint64(i), 0))
	}
	if len(p.items) == 0 {
		return 0, nil
	}
	viewProj := cam.ViewProj()
	plan := p.queue.Build(viewProj, cam.Pos, p.items)
	p.sorted = p.sorted[:0]
	start := 0
	if len(plan.Transparent) > int(p.maxVolumes) {
		start = len(plan.Transparent) - int(p.maxVolumes)
	}
	for _, rd := range plan.Transparent[start:] {
		p.sorted = append(p.sorted, volumes[rd.ID])
	}
	return p.stageSlots(cam, viewportW, viewportH, lights, shadow, p.sorted)
}

// Prepare frustum-culls volumes against cam, sorts visible volumes back-to-front via [Queue], uploads up to MaxVolumes volume uniforms and the frame scene uniform to dev, and returns the number of volumes ready to draw. Zero volumes take a fast path that writes nothing and returns (0, nil). Returns an error wrapping [ErrInvalidFog] if any volume fails validation or the camera view-projection is singular.
func (p *FogVolumePass) Prepare(dev *gpu.Device, cam *scene3d.Camera, viewportW, viewportH float32, lights LightRig, shadow *DirectionalShadowMap, volumes []FogVolume) (int, error) {
	if !p.Valid() {
		return 0, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: fog volume pass is not valid"}
	}
	if dev == nil {
		return 0, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	n, err := p.Stage(cam, viewportW, viewportH, lights, shadow, volumes)
	if err != nil || n == 0 {
		return n, err
	}
	if p.hasDensityActive {
		if err := p.ensureDensityResources(dev); err != nil {
			p.count = 0
			return 0, err
		}
	}
	p.uploadStaged(dev, n)
	return n, nil
}

// PrepareSlots uploads volumes in caller-provided back-to-front order (for example after sorting interleaved with transparent geometry in the caller's [Queue]), capped at MaxVolumes. Zero volumes take a fast path returning (0, nil).
func (p *FogVolumePass) PrepareSlots(dev *gpu.Device, cam *scene3d.Camera, viewportW, viewportH float32, lights LightRig, shadow *DirectionalShadowMap, volumes []FogVolume) (int, error) {
	if !p.Valid() {
		return 0, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: fog volume pass is not valid"}
	}
	if dev == nil {
		return 0, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	n, err := p.stageSlots(cam, viewportW, viewportH, lights, shadow, volumes)
	if err != nil || n == 0 {
		return n, err
	}
	if p.hasDensityActive {
		if err := p.ensureDensityResources(dev); err != nil {
			p.count = 0
			return 0, err
		}
	}
	p.uploadStaged(dev, n)
	return n, nil
}

func (p *FogVolumePass) uploadStaged(dev *gpu.Device, count int) {
	if p.hasAnalyticActive {
		dev.WriteBuffer(p.volBuf, 0, p.volScratch[:uint64(count)*p.volAlign])
	}
	if p.hasDensityActive && p.densityVolBuf != nil {
		dev.WriteBuffer(p.densityVolBuf, 0, p.densityScratch[:uint64(count)*p.densityVolAlign])
	}
	dev.WriteBuffer(p.sceneBuf, 0, p.sceneScratch[:])
}

func (p *FogVolumePass) stageSlots(cam *scene3d.Camera, viewportW, viewportH float32, lights LightRig, shadow *DirectionalShadowMap, volumes []FogVolume) (int, error) {
	p.count = 0
	p.hasAnalyticActive = false
	p.hasDensityActive = false
	p.activeShadowTex = nil
	if cam == nil {
		return 0, fmt.Errorf("%w: nil camera", ErrInvalidFog)
	}
	if len(volumes) == 0 {
		return 0, nil
	}
	if !finite(viewportW) || !finite(viewportH) || viewportW <= 0 || viewportH <= 0 {
		return 0, fmt.Errorf("%w: invalid viewport %vx%v", ErrInvalidFog, viewportW, viewportH)
	}
	viewProj := cam.ViewProj()
	for _, m := range viewProj {
		if !finite(m) {
			return 0, fmt.Errorf("%w: non-finite camera view-projection", ErrInvalidFog)
		}
	}
	invViewProj, ok := viewProj.Inverse()
	if !ok {
		return 0, fmt.Errorf("%w: camera view-projection is not invertible", ErrInvalidFog)
	}
	for _, m := range invViewProj {
		if !finite(m) {
			return 0, fmt.Errorf("%w: non-finite inverse camera view-projection", ErrInvalidFog)
		}
	}

	limit := len(volumes)
	if limit > int(p.maxVolumes) {
		limit = int(p.maxVolumes)
	}
	anyActive := false
	anyAnalytic := false
	anyDensity := false
	for i := range limit {
		if err := volumes[i].Validate(); err != nil {
			return 0, fmt.Errorf("fog volume %d: %w", i, err)
		}
		if volumes[i].DensityVolume != nil {
			if volumes[i].DensityVolume.Texture == nil || !volumes[i].DensityVolume.Texture.Valid() {
				return 0, fmt.Errorf("fog volume %d: %w: density volume requires a valid GPU 3D texture", i, ErrInvalidFog)
			}
			hasFire := volumes[i].DensityVolume.Fire != nil && len(volumes[i].DensityVolume.Fire.EmissionRamp) >= 2
			if volumes[i].Density > 0 || hasFire {
				anyActive = true
				anyDensity = true
			}
		} else if volumes[i].Density > 0 {
			anyActive = true
			anyAnalytic = true
		}
	}
	if !anyActive {
		return 0, nil
	}
	if anyDensity {
		needBytes := uint64(p.maxVolumes) * p.densityVolAlign
		if uint64(len(p.densityScratch)) < needBytes {
			p.densityScratch = make([]byte, needBytes)
		}
	}
	for i := range limit {
		v := volumes[i]
		model, invModel, heightScale, ok := fogVolumeNormalizedModel(v.Transform)
		if !ok {
			return 0, fmt.Errorf("fog volume %d: %w: fog volume transform is not invertible", i, ErrInvalidFog)
		}
		if v.DensityVolume != nil {
			hasFire := v.DensityVolume.Fire != nil && len(v.DensityVolume.Fire.EmissionRamp) >= 2
			if v.Density <= 0 && !hasFire {
				p.slotActive[i] = false
				p.slotIsDensity[i] = false
				p.slotDensityTex[i] = nil
				continue
			}
			p.slotActive[i] = true
			p.slotIsDensity[i] = true
			p.slotDensityTex[i] = v.DensityVolume.Texture
			off := uint64(i) * p.densityVolAlign
			encodeFogVolumeDensityUniform(p.densityScratch[off:off+FogVolumeDensityUniformSize], model, invModel, v)
		} else {
			if v.Density <= 0 {
				p.slotActive[i] = false
				p.slotIsDensity[i] = false
				p.slotDensityTex[i] = nil
				continue
			}
			p.slotActive[i] = true
			p.slotIsDensity[i] = false
			p.slotDensityTex[i] = nil
			off := uint64(i) * p.volAlign
			encodeFogVolumeUniform(p.volScratch[off:off+FogVolumeUniformSize], model, invModel, v, heightScale)
		}
	}
	written := limit
	p.count = written
	p.hasAnalyticActive = anyAnalytic
	p.hasDensityActive = anyDensity

	var shadowViewProj math3d.Mat4
	var shadowSamplesF, shadowBias, shadowStrength float32
	p.activeShadowTex = nil
	if shadow != nil && shadow.Valid() && p.shadowSamples > 0 {
		su := sanitizeShadowUniforms(shadow.Uniforms())
		if su.Strength > 0 {
			shadowViewProj = su.LightViewProj
			shadowSamplesF = float32(p.shadowSamples)
			shadowBias = su.DepthBias
			shadowStrength = su.Strength
			p.activeShadowTex = shadow.DepthTexture()
		}
	}

	amb := fogVolumeExtractAmbient(lights)
	dirToLight, dirCol, hasDir := fogVolumeExtractFirstDirectional(lights)
	var hasDirF float32
	if hasDir {
		hasDirF = 1
	}

	var revZF float32
	if cam.Projection.ReversedZ {
		revZF = 1
	}

	encodeFogVolumeSceneUniform(p.sceneScratch[:], viewProj, invViewProj, shadowViewProj,
		[4]float32{1 / viewportW, 1 / viewportH, shadowSamplesF, shadowBias},
		[4]float32{amb.X, amb.Y, amb.Z, shadowStrength},
		[4]float32{dirToLight.X, dirToLight.Y, dirToLight.Z, hasDirF},
		[4]float32{dirCol.X, dirCol.Y, dirCol.Z, revZF},
	)
	return written, nil
}

// Draw records draws for all prepared fog volumes into pass, which must target ColorFormat with no depth attachment so sceneDepth (which may be nil for unoccluded volumes) can be sampled safely.
func (p *FogVolumePass) Draw(dev *gpu.Device, pass *gpu.RenderPass, sceneDepth *gpu.Texture) error {
	if p == nil {
		return nil
	}
	return p.DrawRange(dev, pass, sceneDepth, 0, p.count)
}

// DrawRange records draws for prepared volume slots [first, first+count) into pass. Used when interleaving fog volumes with transparent draws sorted through [Queue].
func (p *FogVolumePass) DrawRange(dev *gpu.Device, pass *gpu.RenderPass, sceneDepth *gpu.Texture, first, count int) error {
	if p == nil || pass == nil || count <= 0 || p.count == 0 {
		return nil
	}
	if !p.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: fog volume pass is not valid"}
	}
	if dev == nil {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if first < 0 {
		first = 0
	}
	if first >= p.count {
		return nil
	}
	end := first + count
	if end > p.count {
		end = p.count
	}

	bg, err := p.ensureSceneBindGroup(dev, sceneDepth)
	if err != nil {
		return err
	}
	pass.SetVertexBuffer(0, p.cubeVB, 0)
	pass.SetIndexBuffer(p.cubeIB, gpu.IndexUint16, 0)
	var curPipe *gpu.Pipeline
	for slot := first; slot < end; slot++ {
		if !p.slotActive[slot] {
			continue
		}
		if p.slotIsDensity[slot] {
			if p.densityPipe == nil {
				if err := p.ensureDensityResources(dev); err != nil {
					return err
				}
			}
			dbg, err := p.ensureDensityBindGroup(dev, p.slotDensityTex[slot])
			if err != nil {
				return err
			}
			if curPipe != p.densityPipe {
				pass.SetPipeline(p.densityPipe)
				pass.SetBindGroup(0, bg)
				curPipe = p.densityPipe
			}
			pass.SetBindGroup(1, dbg, uint32(uint64(slot)*p.densityVolAlign))
		} else {
			if curPipe != p.pipe {
				pass.SetPipeline(p.pipe)
				pass.SetBindGroup(0, bg)
				curPipe = p.pipe
			}
			pass.SetBindGroup(1, p.volBG, uint32(uint64(slot)*p.volAlign))
		}
		pass.DrawIndexed(36, 0, 0)
	}
	return nil
}

func (p *FogVolumePass) ensureDensityResources(dev *gpu.Device) error {
	if p.densityPipe != nil && p.densityPipe.Valid() {
		return nil
	}
	if !dev.SupportsTexture3D() {
		return gpu.Error{Code: gpu.ErrUnsupported, Message: "render3d: density fog volumes require 3D texture support (Device.SupportsTexture3D is false)"}
	}
	bufSize := uint64(p.maxVolumes) * p.densityVolAlign
	if lim := dev.Limits().MaxBufferSize; lim > 0 && bufSize > lim {
		return fmt.Errorf("%w: MaxVolumes %d density uniform buffer requires %d bytes, exceeding MaxBufferSize %d", ErrInvalidFog, p.maxVolumes, bufSize, lim)
	}
	ok := false
	defer func() {
		if ok {
			return
		}
		if p.densityPipe != nil {
			_ = p.densityPipe.Close()
			p.densityPipe = nil
		}
		if p.densityLayout != nil {
			_ = p.densityLayout.Close()
			p.densityLayout = nil
		}
		if p.densitySamp != nil {
			_ = p.densitySamp.Close()
			p.densitySamp = nil
		}
		if p.densityVolBuf != nil {
			_ = p.densityVolBuf.Close()
			p.densityVolBuf = nil
		}
	}()
	var err error
	if p.densityVolBuf, err = dev.CreateBuffer(p.cx, gpu.BufferDesc{
		Label:    p.label + ".density_volumes",
		Size:     bufSize,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Retained: p.retained,
	}); err != nil {
		return err
	}
	if p.densitySamp, err = dev.CreateSampler(p.cx, gpu.SamplerDesc{
		Label:        p.label + ".density_samp",
		MinFilter:    gpu.FilterLinear,
		MagFilter:    gpu.FilterLinear,
		MipmapFilter: gpu.FilterNearest,
		AddressU:     gpu.AddressClampToEdge,
		AddressV:     gpu.AddressClampToEdge,
		AddressW:     gpu.AddressClampToEdge,
		Retained:     p.retained,
	}); err != nil {
		return err
	}
	if p.densityLayout, err = dev.CreateBindGroupLayoutDesc(p.cx, gpu.BindGroupLayoutDesc{
		Label: p.label + ".density_layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
	}); err != nil {
		return err
	}
	src := FogVolumeDensityWGSL
	if !fogVolumeUsesLinearOutput(p.colorFormat, p.linearOutput) {
		src = fogVolumeDensitySRGBWGSL
	}
	mod, err := compileCachedWGSL(src)
	if err != nil {
		return fmt.Errorf("render3d: compile density fog volume shader: %w", err)
	}
	if p.densityPipe, err = dev.CreatePipeline(p.cx, gpu.PipelineDesc{
		Label:    p.label + ".density_pipeline",
		Vertex:   gpu.ShaderStage{Module: mod, EntryPoint: "vs_fog_volume_density"},
		Fragment: gpu.ShaderStage{Module: mod, EntryPoint: "fs_fog_volume_density"},
		Layouts:  []*gpu.BindGroupLayout{p.sceneLayout, p.densityLayout},
		VertexBuffers: []gpu.VertexBufferLayout{{
			Stride:   3 * 4,
			StepMode: gpu.StepVertex,
			Attributes: []gpu.VertexAttribute{{
				Location: 0,
				Offset:   0,
				Format:   gpu.VertexFloat32x3,
			}},
		}},
		Primitive: gpu.PrimitiveState{
			Topology:  gpu.TopologyTriangleList,
			FrontFace: gpu.FrontCCW,
			CullMode:  gpu.CullFront,
		},
		Targets: []gpu.ColorTargetState{{
			Format:    p.colorFormat,
			Blend:     gpu.BlendPremultipliedAlpha(),
			WriteMask: gpu.ColorWriteAll,
		}},
		Retained: p.retained,
	}); err != nil {
		return err
	}
	if p.densityBGs == nil {
		p.densityBGs = make(map[*gpu.Texture]*gpu.BindGroup)
	}
	ok = true
	return nil
}

func (p *FogVolumePass) ensureDensityBindGroup(dev *gpu.Device, tex *gpu.Texture) (*gpu.BindGroup, error) {
	if tex == nil || !tex.Valid() {
		return nil, fmt.Errorf("%w: invalid 3D density texture", ErrInvalidFog)
	}
	if bg, ok := p.densityBGs[tex]; ok && bg != nil && bg.Valid() {
		return bg, nil
	}
	// Evict any stale closed textures before inserting.
	for k, bg := range p.densityBGs {
		if k == nil || !k.Valid() {
			if bg != nil {
				_ = bg.Close()
			}
			delete(p.densityBGs, k)
		}
	}
	bg, err := dev.CreateBindGroupDesc(p.cx, gpu.BindGroupDesc{
		Label:  p.label + ".density_bg",
		Layout: p.densityLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: p.densityVolBuf, Size: FogVolumeDensityUniformSize},
			{Binding: 1, Texture: tex},
			{Binding: 2, Sampler: p.densitySamp},
		},
	})
	if err != nil {
		return nil, err
	}
	p.densityBGs[tex] = bg
	return bg, nil
}

// Apply opens a color-only [gpu.LoadLoad] render pass on dstColor (or the swapchain when dstColor is nil), draws all prepared fog volumes with sceneDepth bound, and ends the pass. Does nothing when Count() == 0.
func (p *FogVolumePass) Apply(dev *gpu.Device, rec RenderPassRecorder, dstColor, sceneDepth *gpu.Texture) error {
	if p == nil || p.count == 0 {
		return nil
	}
	if !p.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: fog volume pass is not valid"}
	}
	if dev == nil {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if rec == nil {
		return fmt.Errorf("%w: nil render pass recorder", ErrInvalidFog)
	}
	if dstColor != nil && !dstColor.Valid() {
		return fmt.Errorf("%w: invalid destination color texture", ErrInvalidFog)
	}
	if sceneDepth != nil && !sceneDepth.Valid() {
		return fmt.Errorf("%w: invalid scene depth texture", ErrInvalidFog)
	}
	pass := rec.BeginRenderPass(gpu.RenderPassDesc{
		Label: p.label,
		ColorAttachments: []gpu.ColorAttachment{{
			Texture: dstColor,
			LoadOp:  gpu.LoadLoad,
			StoreOp: gpu.StoreStore,
		}},
	})
	if pass == nil {
		return nil
	}
	err := p.Draw(dev, pass, sceneDepth)
	pass.End()
	return err
}

func (p *FogVolumePass) ensureSceneBindGroup(dev *gpu.Device, sceneDepth *gpu.Texture) (*gpu.BindGroup, error) {
	hasDepth := sceneDepth != nil && sceneDepth.Valid()
	depthTex := p.dummyDepth
	depthModeBuf := p.depthDisabledBuf
	if hasDepth {
		depthTex = sceneDepth
		depthModeBuf = p.depthEnabledBuf
	}
	shadowTex := p.dummyDepth
	if p.activeShadowTex != nil && p.activeShadowTex.Valid() {
		shadowTex = p.activeShadowTex
	}
	if p.cachedSceneBG != nil && p.cachedSceneBG.Valid() &&
		p.cachedDepthTex == depthTex &&
		p.cachedShadowTex == shadowTex &&
		p.cachedHasDepth == hasDepth {
		return p.cachedSceneBG, nil
	}
	bg, err := dev.CreateBindGroupDesc(p.cx, gpu.BindGroupDesc{
		Label:  p.label + ".scene_bg",
		Layout: p.sceneLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: p.sceneBuf, Size: FogVolumeSceneUniformSize},
			{Binding: 1, Texture: depthTex},
			{Binding: 2, Sampler: p.depthSamp},
			{Binding: 3, Texture: shadowTex},
			{Binding: 4, Sampler: p.shadowSamp},
			{Binding: 5, Buffer: depthModeBuf, Size: fogVolumeDepthModeUniformSize},
		},
	})
	if err != nil {
		return nil, err
	}
	if p.cachedSceneBG != nil {
		_ = p.cachedSceneBG.Close()
	}
	p.cachedSceneBG = bg
	p.cachedDepthTex = depthTex
	p.cachedShadowTex = shadowTex
	p.cachedHasDepth = hasDepth
	return bg, nil
}

// Close releases all GPU resources held by p. Safe to call on nil or more than once.
func (p *FogVolumePass) Close() error {
	if p == nil {
		return nil
	}
	p.closed = true
	p.count = 0
	p.activeShadowTex = nil
	p.cachedDepthTex = nil
	p.cachedShadowTex = nil
	var err error
	closeAll := func(cs ...interface{ Close() error }) {
		for _, c := range cs {
			if c != nil {
				err = errors.Join(err, c.Close())
			}
		}
	}
	if p.cachedSceneBG != nil {
		closeAll(p.cachedSceneBG)
		p.cachedSceneBG = nil
	}
	for k, bg := range p.densityBGs {
		if bg != nil {
			closeAll(bg)
		}
		delete(p.densityBGs, k)
	}
	p.densityBGs = nil
	if p.densityPipe != nil {
		closeAll(p.densityPipe)
		p.densityPipe = nil
	}
	if p.densityLayout != nil {
		closeAll(p.densityLayout)
		p.densityLayout = nil
	}
	if p.densitySamp != nil {
		closeAll(p.densitySamp)
		p.densitySamp = nil
	}
	if p.densityVolBuf != nil {
		closeAll(p.densityVolBuf)
		p.densityVolBuf = nil
	}
	if p.pipe != nil {
		closeAll(p.pipe)
		p.pipe = nil
	}
	if p.volBG != nil {
		closeAll(p.volBG)
		p.volBG = nil
	}
	if p.volLayout != nil {
		closeAll(p.volLayout)
		p.volLayout = nil
	}
	if p.sceneLayout != nil {
		closeAll(p.sceneLayout)
		p.sceneLayout = nil
	}
	if p.shadowSamp != nil {
		closeAll(p.shadowSamp)
		p.shadowSamp = nil
	}
	if p.depthSamp != nil {
		closeAll(p.depthSamp)
		p.depthSamp = nil
	}
	if p.dummyDepth != nil {
		closeAll(p.dummyDepth)
		p.dummyDepth = nil
	}
	if p.volBuf != nil {
		closeAll(p.volBuf)
		p.volBuf = nil
	}
	if p.depthDisabledBuf != nil {
		closeAll(p.depthDisabledBuf)
		p.depthDisabledBuf = nil
	}
	if p.depthEnabledBuf != nil {
		closeAll(p.depthEnabledBuf)
		p.depthEnabledBuf = nil
	}
	if p.sceneBuf != nil {
		closeAll(p.sceneBuf)
		p.sceneBuf = nil
	}
	if p.cubeIB != nil {
		closeAll(p.cubeIB)
		p.cubeIB = nil
	}
	if p.cubeVB != nil {
		closeAll(p.cubeVB)
		p.cubeVB = nil
	}
	return err
}

func encodeFogVolumeSceneUniform(dst []byte, viewProj, invViewProj, shadowViewProj math3d.Mat4, viewportInv, ambient, dirToLight, dirColor [4]float32) {
	fogPutMat4(dst[0:64], viewProj)
	fogPutMat4(dst[64:128], invViewProj)
	fogPutMat4(dst[128:192], shadowViewProj)
	fogPutVec4(dst[192:208], viewportInv)
	fogPutVec4(dst[208:224], ambient)
	fogPutVec4(dst[224:240], dirToLight)
	fogPutVec4(dst[240:256], dirColor)
}

func encodeFogVolumeUniform(dst []byte, model, invModel math3d.Mat4, v FogVolume, heightScale float32) {
	fogPutMat4(dst[0:64], model)
	fogPutMat4(dst[64:128], invModel)
	fogPutVec4(dst[128:144], [4]float32{v.Color[0], v.Color[1], v.Color[2], v.Density})
	fogPutVec4(dst[144:160], [4]float32{v.Emission[0], v.Emission[1], v.Emission[2], v.HeightFalloff})
	fogPutVec4(dst[160:176], [4]float32{float32(v.Shape), v.EdgeFade, v.Anisotropy, heightScale})
}

func fogPutMat4(dst []byte, m math3d.Mat4) {
	for i, f := range m {
		binary.LittleEndian.PutUint32(dst[i*4:], math.Float32bits(f))
	}
}

// fogVolumeCubeGeometry builds a unit cube [-0.5, 0.5]^3 (8 vertices, 36 uint16 indices, CCW from outside).
func fogVolumeCubeGeometry() (verts, indices []byte) {
	positions := [8][3]float32{
		{-0.5, -0.5, -0.5},
		{+0.5, -0.5, -0.5},
		{+0.5, +0.5, -0.5},
		{-0.5, +0.5, -0.5},
		{-0.5, -0.5, +0.5},
		{+0.5, -0.5, +0.5},
		{+0.5, +0.5, +0.5},
		{-0.5, +0.5, +0.5},
	}
	idx := [36]uint16{
		4, 5, 6, 4, 6, 7, // +Z
		1, 0, 3, 1, 3, 2, // -Z
		5, 1, 2, 5, 2, 6, // +X
		0, 4, 7, 0, 7, 3, // -X
		7, 6, 2, 7, 2, 3, // +Y
		0, 1, 5, 0, 5, 4, // -Y
	}
	verts = make([]byte, len(positions)*3*4)
	off := 0
	for _, p := range positions {
		binary.LittleEndian.PutUint32(verts[off:], math.Float32bits(p[0]))
		binary.LittleEndian.PutUint32(verts[off+4:], math.Float32bits(p[1]))
		binary.LittleEndian.PutUint32(verts[off+8:], math.Float32bits(p[2]))
		off += 12
	}
	indices = make([]byte, len(idx)*2)
	for i, v := range idx {
		binary.LittleEndian.PutUint16(indices[i*2:], v)
	}
	return verts, indices
}
