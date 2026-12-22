package render3d

import (
	"errors"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ErrInvalidWater is wrapped by validation and runtime errors returned by
// [WaterPassOptions.Validate], [WaterOptions.Validate], [NewWaterPass], and
// [WaterPass.DrawWater].
var ErrInvalidWater = errors.New("render3d: invalid water configuration")

const (
	waterUniformSize        = 448
	waterDrawInitialCap     = 64
	waterUnframedRetiredCap = 16
	waterProceduralNormSize = 64
	waterResourceOwner      = "water"
)

const waterWGSL = DepthHelpersWGSL + `
struct WaterUniform {
	view_proj: mat4x4<f32>,
	proj: mat4x4<f32>,
	model: mat4x4<f32>,
	normal_col0: vec4<f32>,
	normal_col1: vec4<f32>,
	normal_col2: vec4<f32>,
	eye: vec4<f32>,
	shallow_color: vec4<f32>,  // rgb=shallow, w=absorption_depth
	deep_color: vec4<f32>,     // rgb=deep, w=opacity
	sky_color: vec4<f32>,      // rgb=sky, w=refl_strength
	horizon_color: vec4<f32>,  // rgb=horizon, w=roughness
	fresnel_params: vec4<f32>, // x=f0, y=fresnel_power, z=refl_distort, w=refract_distort
	wave_params: vec4<f32>,    // x=time, y=wave_scale, z=wave_speed, w=wave_strength
	flow_dirs: vec4<f32>,      // xy=flow_dir_a, zw=flow_dir_b
	sun_dir: vec4<f32>,        // xyz=sun travel dir, w=sun_intensity
	sun_color: vec4<f32>,      // rgb=sun color, w=use_mesh_uv
	foam_color: vec4<f32>,     // rgb=foam color, w=foam_depth
	flags: vec4<f32>,          // x=has_refl, y=has_scene_color, z=has_scene_depth, w=foam_intensity
	depth_flags: vec4<f32>,    // x=manual_depth_test
}

@group(0) @binding(0) var<uniform> u: WaterUniform;
@group(0) @binding(1) var refl_tex: texture_2d<f32>;
@group(0) @binding(2) var scene_color_tex: texture_2d<f32>;
@group(0) @binding(3) var scene_depth_tex: texture_depth_2d;
@group(0) @binding(4) var normal_tex: texture_2d<f32>;
@group(0) @binding(5) var linear_clamp_samp: sampler;
@group(0) @binding(6) var depth_samp: sampler;
@group(0) @binding(7) var normal_samp: sampler;

struct WaterVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

struct WaterVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) proj_clip: vec4<f32>,
	@location(1) world_pos: vec3<f32>,
	@location(2) world_normal: vec3<f32>,
	@location(3) uv: vec2<f32>,
}

// pow with base e instead of exp so the software GPU VM evaluates Beer-Lambert absorption accurately (nsgo-dev/nsgo#2334).
fn water_exp(x: f32) -> f32 {
	return pow(2.718281828, x);
}

@vertex
fn vs_water(in: WaterVertexIn) -> WaterVertexOut {
	var out: WaterVertexOut;
	let world = u.model * vec4<f32>(in.pos, 1.0);
	let clip = u.view_proj * world;
	let nmat = mat3x3<f32>(u.normal_col0.xyz, u.normal_col1.xyz, u.normal_col2.xyz);
	var wn = nmat * in.normal;
	if (dot(wn, wn) <= 1e-10) {
		wn = vec3<f32>(0.0, 1.0, 0.0);
	}
	out.clip = clip;
	out.proj_clip = clip;
	out.world_pos = world.xyz;
	out.world_normal = normalize(wn);
	out.uv = in.uv;
	return out;
}

@fragment
fn fs_water(in: WaterVertexOut) -> @location(0) vec4<f32> {
	let inv_w = 1.0 / max(abs(in.proj_clip.w), 1e-6);
	let ndc_xy = in.proj_clip.xy * inv_w;
	let lo = vec2<f32>(0.001, 0.001);
	let hi = vec2<f32>(0.999, 0.999);
	let base_uv = clamp(vec2<f32>(ndc_xy.x * 0.5 + 0.5, 0.5 - ndc_xy.y * 0.5), lo, hi);
	let frag_d = clamp(in.proj_clip.z * inv_w, 0.0, 1.0);
	let is_rev = is_reversed_z_proj(u.proj);

	let has_refl = u.flags.x > 0.5;
	let has_scene_color = u.flags.y > 0.5;
	let has_scene_depth = u.flags.z > 0.5;
	let manual_depth_test = u.depth_flags.x > 0.5;

	let depth_eps = select(1e-6, max(frag_d * 1e-4, 1e-7), is_rev);

	var scene_d: f32 = select(1.0, 0.0, is_rev);
	if (has_scene_depth) {
		scene_d = textureSampleLevel(scene_depth_tex, depth_samp, base_uv, 0);
		if (manual_depth_test) {
			let occluded = select(frag_d > scene_d + depth_eps, frag_d < scene_d - depth_eps, is_rev);
			if (occluded) {
				discard;
			}
		}
	}

	// Dual-scrolling tangent-space normal ripples.
	let t = u.wave_params.x;
	let wave_scale = u.wave_params.y;
	let wave_speed = u.wave_params.z;
	let wave_strength = u.wave_params.w;

	let base_coord = select(in.world_pos.xz, in.uv, u.sun_color.w > 0.5);
	let uv_a = base_coord * wave_scale + u.flow_dirs.xy * (t * wave_speed);
	let uv_b = base_coord * (wave_scale * 1.37) + u.flow_dirs.zw * (t * wave_speed * 0.85) + vec2<f32>(0.37, 0.71);
	let n1 = textureSampleLevel(normal_tex, normal_samp, uv_a, 0.0).xyz * 2.0 - vec3<f32>(1.0, 1.0, 1.0);
	let n2 = textureSampleLevel(normal_tex, normal_samp, uv_b, 0.0).xyz * 2.0 - vec3<f32>(1.0, 1.0, 1.0);
	let n_ts = normalize(vec3<f32>((n1.xy + n2.xy) * wave_strength, 1.0));

	let geom_n = normalize(in.world_normal);
	var ref_axis = vec3<f32>(1.0, 0.0, 0.0);
	if (abs(geom_n.x) > 0.9) {
		ref_axis = vec3<f32>(0.0, 0.0, 1.0);
	}
	let T = normalize(cross(ref_axis, geom_n));
	let B = cross(geom_n, T);
	let N = normalize(T * n_ts.x + B * n_ts.y + geom_n * n_ts.z);

	let v_raw = u.eye.xyz - in.world_pos * u.eye.w;
	var V = vec3<f32>(0.0, 1.0, 0.0);
	if (dot(v_raw, v_raw) > 1e-10) {
		V = normalize(v_raw);
	}

	// Linear water column depth & normal-distorted underwater refraction.
	let water_lin = linear_view_depth(frag_d, u.proj);
	let abs_depth = max(u.shallow_color.w, 0.001);
	var water_depth: f32 = abs_depth * 4.0;
	var has_floor = false;
	if (has_scene_depth && !is_sky_depth(scene_d, u.proj)) {
		let scene_lin = linear_view_depth(scene_d, u.proj);
		water_depth = max(scene_lin - water_lin, 0.0);
		has_floor = true;
	}

	let refract_distort = u.fresnel_params.w;
	var refract_uv = clamp(base_uv + n_ts.xy * refract_distort, lo, hi);
	var refract_depth = water_depth;
	if (has_scene_depth) {
		let d_dist = textureSampleLevel(scene_depth_tex, depth_samp, refract_uv, 0);
		// Prevent above-water objects and sky-cleared open water from bleeding into
		// underwater refraction around submerged silhouettes.
		let above_water = select(d_dist < frag_d - depth_eps, d_dist > frag_d + depth_eps, is_rev);
		if (above_water) {
			refract_uv = base_uv;
		} else if (is_sky_depth(d_dist, u.proj)) {
			if (has_floor) {
				refract_uv = base_uv;
			} else {
				refract_depth = abs_depth * 4.0;
			}
		} else {
			refract_depth = max(linear_view_depth(d_dist, u.proj) - water_lin, 0.0);
		}
	}

	// Beer-Lambert depth absorption: transmittance = exp(-depth / absorption_depth).
	let transmittance = water_exp(-min(refract_depth / abs_depth, 80.0));
	var underwater = mix(u.deep_color.rgb, u.shallow_color.rgb, transmittance);
	if (has_scene_color) {
		let bg = textureSampleLevel(scene_color_tex, linear_clamp_samp, refract_uv, 0.0).rgb;
		let bg_tinted = bg * mix(vec3<f32>(1.0, 1.0, 1.0), u.shallow_color.rgb, 0.35);
		underwater = mix(u.deep_color.rgb, bg_tinted, transmittance);
	}

	// Planar reflection or analytical sky/horizon fallback.
	var refl_rgb: vec3<f32>;
	if (has_refl) {
		let refl_distort = u.fresnel_params.z;
		let refl_uv = clamp(base_uv + n_ts.xy * refl_distort, lo, hi);
		refl_rgb = textureSampleLevel(refl_tex, linear_clamp_samp, refl_uv, 0.0).rgb;
	} else {
		let r_dir = reflect(-V, N);
		let sky_t = clamp(r_dir.y, 0.0, 1.0);
		refl_rgb = mix(u.horizon_color.rgb, u.sky_color.rgb, sqrt(sky_t));
	}

	// Schlick Fresnel blending (F0 = 0.02 default).
	let ndotv = clamp(dot(N, V), 0.0, 1.0);
	let f0 = u.fresnel_params.x;
	let f_pow = u.fresnel_params.y;
	let om = 1.0 - ndotv;
	let f_term = select(0.0, pow(max(om, 1e-6), f_pow), om > 1e-6);
	let fresnel = clamp(f0 + (1.0 - f0) * f_term, 0.0, 1.0);
	let refl_weight = clamp(fresnel * u.sky_color.w, 0.0, 1.0);
	var col = mix(underwater, refl_rgb, refl_weight);

	// Sun directional GGX specular highlight.
	let sun_intensity = u.sun_dir.w;
	if (sun_intensity > 0.0) {
		let L = normalize(-u.sun_dir.xyz);
		let ndotl = max(dot(N, L), 0.0);
		if (ndotl > 0.0) {
			let h_raw = L + V;
			if (dot(h_raw, h_raw) > 1e-10) {
				let H = normalize(h_raw);
				let ndoth = max(dot(N, H), 0.0);
				let rough = clamp(u.horizon_color.w, 0.03, 1.0);
				let a = rough * rough;
				let a2 = a * a;
				let denom = ndoth * ndoth * (a2 - 1.0) + 1.0;
				let D = a2 / max(3.14159265 * denom * denom, 1e-5);
				let spec = D * 0.25 * (0.2 + 0.8 * fresnel) * ndotl;
				col = col + u.sun_color.rgb * (spec * sun_intensity);
			}
		}
	}

	// Shoreline / intersection foam where water column depth < FoamDepth.
	let foam_depth = u.foam_color.w;
	let foam_intensity = u.flags.w;
	if (has_floor && foam_depth > 0.0 && foam_intensity > 0.0 && water_depth < foam_depth) {
		let shore_t = 1.0 - clamp(water_depth / foam_depth, 0.0, 1.0);
		let foam_noise = clamp(0.55 + 0.45 * (n1.x + n2.y), 0.0, 1.0);
		let foam_mask = clamp(shore_t * shore_t * 0.5 + shore_t * foam_noise, 0.0, 1.0) * foam_intensity;
		col = mix(col, u.foam_color.rgb, clamp(foam_mask, 0.0, 1.0));
	}

	return vec4<f32>(col, u.deep_color.w);
}
`

// WaterPassOptions configures [NewWaterPass].
type WaterPassOptions struct {
	// Label names GPU resources and pipelines in capture tools (defaults to "render3d.water").
	Label string
	// ColorFormat sets the render pass color target format. Zero defaults to dev.SurfaceFormat() (or FormatRGBA8Unorm).
	ColorFormat gpu.TextureFormat
	// DepthFormat optionally sets the depth attachment format of the pass where DrawWater renders.
	// Leave zero ([gpu.FormatUndefined]) for a color-only pass after opaque rendering (avoiding
	// simultaneous depth-attachment + sampled-depth aliasing across backends while still performing
	// exact foreground occlusion against [WaterOptions.SceneDepth]).
	DepthFormat gpu.TextureFormat
	// DepthWrite enables writing water depth when DepthFormat is set (default false).
	DepthWrite bool
	// SampleCount sets the MSAA sample count of the render pass (0 or 1 = single-sampled; 2 or 4 = MSAA).
	SampleCount uint32
	// ReversedZ selects reversed-Z [1, 0] depth comparison and depth reconstruction.
	ReversedZ bool
	// Retained opts GPU resources into automatic recreation after device loss.
	Retained bool
}

// Validate checks that every field of o is valid. Every error wraps [ErrInvalidWater].
func (o WaterPassOptions) Validate() error {
	if o.ColorFormat != gpu.FormatUndefined && (o.ColorFormat.IsDepthStencil() || o.ColorFormat.IsCompressed()) {
		return fmt.Errorf("%w: unsupported ColorFormat %s", ErrInvalidWater, o.ColorFormat)
	}
	if o.DepthFormat != gpu.FormatUndefined && !o.DepthFormat.IsDepthStencil() {
		return fmt.Errorf("%w: DepthFormat %s must be a depth/stencil format", ErrInvalidWater, o.DepthFormat)
	}
	if o.SampleCount != 0 && o.SampleCount != 1 && o.SampleCount != 2 && o.SampleCount != 4 {
		return fmt.Errorf("%w: SampleCount %d must be 0, 1, 2, or 4", ErrInvalidWater, o.SampleCount)
	}
	return nil
}

// WaterOptions configures one water surface draw recorded by [WaterPass.DrawWater].
type WaterOptions struct {
	// ReflectionTexture optionally supplies a planar reflection texture (such as
	// [PlanarReflectionPass.ReflectionTexture]). When nil, the water falls back to an
	// analytical sky/horizon gradient driven by SkyColor and HorizonColor.
	ReflectionTexture *GPUTexture
	// SceneColor optionally supplies the opaque scene color snapshot (such as
	// [FramebufferSnapshot.Texture]) for normal-distorted underwater refraction.
	SceneColor *GPUTexture
	// SceneDepth optionally supplies the opaque scene depth texture (texture_depth_2d,
	// such as [RenderTexture.DepthTexture]) for Beer-Lambert depth absorption, refraction
	// above-water clamping, shoreline foam, and color-only foreground occlusion.
	SceneDepth *gpu.Texture
	// NormalMap optionally overrides the pass's built-in tileable procedural normal map.
	NormalMap *GPUTexture
	// NormalSampler optionally overrides the linear-repeat sampler used for NormalMap.
	NormalSampler *GPUSampler

	// ShallowColor is the water tint near shallow depths (defaults to {0.08, 0.46, 0.52}).
	ShallowColor math3d.Vec3
	// DeepColor is the water color approached exponentially at depths beyond AbsorptionDepth
	// (defaults to {0.02, 0.11, 0.22}).
	DeepColor math3d.Vec3
	// AbsorptionDepth is the Beer-Lambert characteristic depth in world units where
	// transmittance drops to 1/e (zero defaults to 3.0).
	AbsorptionDepth float32

	// FresnelF0 is the normal-incidence reflectance in [0, 1] (zero defaults to 0.02).
	FresnelF0 float32
	// FresnelPower is the Schlick Fresnel exponent (zero defaults to 5.0).
	FresnelPower float32
	// ReflectionStrength scales reflection contribution in [0, 1] (zero defaults to 1.0).
	ReflectionStrength float32
	// ReflectionDistortion scales normal-map XY perturbation of planar reflection UVs.
	ReflectionDistortion float32
	// RefractionDistortion scales normal-map XY perturbation of underwater refraction UVs.
	RefractionDistortion float32

	// Time is the animation clock in seconds driving dual-scrolling ripple UV offsets.
	Time float32
	// WaveScale scales ripple tiling density (zero defaults to 0.35).
	WaveScale float32
	// WaveSpeed scales ripple scrolling speed in UV units per second.
	WaveSpeed float32
	// WaveStrength scales tangent-space ripple normal amplitude (0 = mirror-flat calm water).
	WaveStrength float32
	// FlowDirA and FlowDirB are the scroll direction vectors of the two normal layers.
	FlowDirA math3d.Vec2
	FlowDirB math3d.Vec2
	// UseMeshUV tiles ripples in mesh UV space instead of world XZ coordinates.
	UseMeshUV bool

	// SunDir is the travel direction of directional sunlight (matching [DirectionalLight.Direction],
	// e.g. {0.35, -0.8, -0.45}). Zero defaults to {0.35, -0.8, -0.45}.
	SunDir math3d.Vec3
	// SunColor is the sun specular RGB color (zero defaults to {1.0, 0.96, 0.88}).
	SunColor math3d.Vec3
	// SunIntensity scales the GGX sun specular highlight (0 disables sun specular).
	SunIntensity float32
	// Roughness controls the GGX sun specular roughness in [0.03, 1.0] (zero defaults to 0.08).
	Roughness float32

	// FoamDepth is the maximum water column depth in world units where shoreline foam appears
	// (0 disables shoreline foam).
	FoamDepth float32
	// FoamColor is the shoreline foam RGB color (zero defaults to {0.92, 0.96, 0.98}).
	FoamColor math3d.Vec3
	// FoamIntensity scales shoreline foam opacity in [0, 1].
	FoamIntensity float32

	// SkyColor and HorizonColor define the fallback analytical sky reflection when ReflectionTexture is nil.
	SkyColor     math3d.Vec3
	HorizonColor math3d.Vec3

	// Opacity sets output alpha in [0, 1] (zero defaults to 1.0).
	Opacity float32
}

// DefaultWaterOptions returns ready-to-render real-time water defaults with
// Beer-Lambert teal-to-deep-blue absorption, air-water Fresnel (F0 = 0.02),
// dual-scrolling animated ripples, crisp sun specular, and shoreline foam.
func DefaultWaterOptions() WaterOptions {
	return WaterOptions{
		ShallowColor:         math3d.Vec3{X: 0.08, Y: 0.46, Z: 0.52},
		DeepColor:            math3d.Vec3{X: 0.02, Y: 0.11, Z: 0.22},
		AbsorptionDepth:      3.0,
		FresnelF0:            0.02,
		FresnelPower:         5.0,
		ReflectionStrength:   1.0,
		ReflectionDistortion: 0.04,
		RefractionDistortion: 0.03,
		WaveScale:            0.35,
		WaveSpeed:            0.06,
		WaveStrength:         0.35,
		FlowDirA:             math3d.Vec2{X: 1.0, Y: 0.35},
		FlowDirB:             math3d.Vec2{X: -0.45, Y: 0.9},
		SunDir:               math3d.Vec3{X: 0.35, Y: -0.8, Z: -0.45},
		SunColor:             math3d.Vec3{X: 1.0, Y: 0.96, Z: 0.88},
		SunIntensity:         1.5,
		Roughness:            0.08,
		FoamDepth:            0.6,
		FoamColor:            math3d.Vec3{X: 0.92, Y: 0.96, Z: 0.98},
		FoamIntensity:        0.85,
		SkyColor:             math3d.Vec3{X: 0.18, Y: 0.44, Z: 0.82},
		HorizonColor:         math3d.Vec3{X: 0.68, Y: 0.82, Z: 0.94},
		Opacity:              1.0,
	}
}

// Validate checks that every field of o is finite and within its valid range.
// Every error wraps [ErrInvalidWater].
func (o WaterOptions) Validate() error {
	checkColor := func(name string, c math3d.Vec3) error {
		for _, v := range [...]float32{c.X, c.Y, c.Z} {
			if !finite(v) || v < 0 {
				return fmt.Errorf("%w: %s %v must be finite and >= 0", ErrInvalidWater, name, c)
			}
		}
		return nil
	}
	if err := checkColor("ShallowColor", o.ShallowColor); err != nil {
		return err
	}
	if err := checkColor("DeepColor", o.DeepColor); err != nil {
		return err
	}
	if err := checkColor("SunColor", o.SunColor); err != nil {
		return err
	}
	if err := checkColor("FoamColor", o.FoamColor); err != nil {
		return err
	}
	if err := checkColor("SkyColor", o.SkyColor); err != nil {
		return err
	}
	if err := checkColor("HorizonColor", o.HorizonColor); err != nil {
		return err
	}
	if !finite(o.AbsorptionDepth) || o.AbsorptionDepth < 0 {
		return fmt.Errorf("%w: AbsorptionDepth %v must be finite and >= 0", ErrInvalidWater, o.AbsorptionDepth)
	}
	if !finite(o.FresnelF0) || o.FresnelF0 < 0 || o.FresnelF0 > 1 {
		return fmt.Errorf("%w: FresnelF0 %v must be in [0, 1]", ErrInvalidWater, o.FresnelF0)
	}
	if !finite(o.FresnelPower) || o.FresnelPower < 0 {
		return fmt.Errorf("%w: FresnelPower %v must be finite and >= 0", ErrInvalidWater, o.FresnelPower)
	}
	if !finite(o.ReflectionStrength) || o.ReflectionStrength < 0 || o.ReflectionStrength > 1 {
		return fmt.Errorf("%w: ReflectionStrength %v must be in [0, 1]", ErrInvalidWater, o.ReflectionStrength)
	}
	if !finite(o.ReflectionDistortion) || o.ReflectionDistortion < 0 {
		return fmt.Errorf("%w: ReflectionDistortion %v must be finite and >= 0", ErrInvalidWater, o.ReflectionDistortion)
	}
	if !finite(o.RefractionDistortion) || o.RefractionDistortion < 0 {
		return fmt.Errorf("%w: RefractionDistortion %v must be finite and >= 0", ErrInvalidWater, o.RefractionDistortion)
	}
	if !finite(o.Time) || !finite(o.WaveScale) || o.WaveScale < 0 || !finite(o.WaveSpeed) || !finite(o.WaveStrength) || o.WaveStrength < 0 {
		return fmt.Errorf("%w: wave parameters must be finite and non-negative", ErrInvalidWater)
	}
	if !finite(o.FlowDirA.X) || !finite(o.FlowDirA.Y) || !finite(o.FlowDirB.X) || !finite(o.FlowDirB.Y) {
		return fmt.Errorf("%w: FlowDirA/FlowDirB must be finite", ErrInvalidWater)
	}
	if !finite(o.SunDir.X) || !finite(o.SunDir.Y) || !finite(o.SunDir.Z) {
		return fmt.Errorf("%w: SunDir %v must be finite", ErrInvalidWater, o.SunDir)
	}
	if !finite(o.SunIntensity) || o.SunIntensity < 0 {
		return fmt.Errorf("%w: SunIntensity %v must be finite and >= 0", ErrInvalidWater, o.SunIntensity)
	}
	if !finite(o.Roughness) || o.Roughness < 0 || o.Roughness > 1 {
		return fmt.Errorf("%w: Roughness %v must be in [0, 1]", ErrInvalidWater, o.Roughness)
	}
	if !finite(o.FoamDepth) || o.FoamDepth < 0 {
		return fmt.Errorf("%w: FoamDepth %v must be finite and >= 0", ErrInvalidWater, o.FoamDepth)
	}
	if !finite(o.FoamIntensity) || o.FoamIntensity < 0 || o.FoamIntensity > 1 {
		return fmt.Errorf("%w: FoamIntensity %v must be in [0, 1]", ErrInvalidWater, o.FoamIntensity)
	}
	if !finite(o.Opacity) || o.Opacity < 0 || o.Opacity > 1 {
		return fmt.Errorf("%w: Opacity %v must be in [0, 1]", ErrInvalidWater, o.Opacity)
	}
	if err := validateSampled2DColorTexture(ErrInvalidWater, "ReflectionTexture", o.ReflectionTexture); err != nil {
		return err
	}
	if err := validateSampled2DColorTexture(ErrInvalidWater, "SceneColor", o.SceneColor); err != nil {
		return err
	}
	if err := validateSampled2DDepthTexture(ErrInvalidWater, "SceneDepth", o.SceneDepth); err != nil {
		return err
	}
	if err := validateSampled2DColorTexture(ErrInvalidWater, "NormalMap", o.NormalMap); err != nil {
		return err
	}
	if o.NormalSampler != nil && !o.NormalSampler.Valid() {
		return fmt.Errorf("%w: NormalSampler is not valid", ErrInvalidWater)
	}
	return nil
}

func (o WaterOptions) normalized() WaterOptions {
	defs := DefaultWaterOptions()
	if o.ShallowColor == (math3d.Vec3{}) && o.DeepColor == (math3d.Vec3{}) {
		o.ShallowColor = defs.ShallowColor
		o.DeepColor = defs.DeepColor
	}
	if o.AbsorptionDepth == 0 {
		o.AbsorptionDepth = defs.AbsorptionDepth
	}
	if o.FresnelF0 == 0 {
		o.FresnelF0 = defs.FresnelF0
	}
	if o.FresnelPower == 0 {
		o.FresnelPower = defs.FresnelPower
	}
	if o.ReflectionStrength == 0 {
		o.ReflectionStrength = defs.ReflectionStrength
	}
	if o.WaveScale == 0 {
		o.WaveScale = defs.WaveScale
	}
	if o.FlowDirA == (math3d.Vec2{}) {
		o.FlowDirA = defs.FlowDirA
	}
	if o.FlowDirB == (math3d.Vec2{}) {
		o.FlowDirB = defs.FlowDirB
	}
	if o.SunDir.LenSq() <= 1e-12 {
		o.SunDir = defs.SunDir
	}
	o.SunDir = o.SunDir.Norm()
	if o.SunColor == (math3d.Vec3{}) {
		o.SunColor = defs.SunColor
	}
	if o.Roughness == 0 {
		o.Roughness = defs.Roughness
	}
	if o.FoamColor == (math3d.Vec3{}) {
		o.FoamColor = defs.FoamColor
	}
	if o.SkyColor == (math3d.Vec3{}) && o.HorizonColor == (math3d.Vec3{}) {
		o.SkyColor = defs.SkyColor
		o.HorizonColor = defs.HorizonColor
	}
	if o.Opacity == 0 {
		o.Opacity = defs.Opacity
	}
	return o
}

// generateWaterNormalMap synthesizes a deterministic seamless tileable
// tangent-space RGBA8 normal map from periodic multi-frequency wave harmonics.
func generateWaterNormalMap(size int) []byte {
	type wave struct {
		kx, ky float64
		amp    float64
		phase  float64
	}
	waves := [...]wave{
		{1, 2, 0.22, 0.4},
		{-2, 1, 0.18, 1.7},
		{3, -1, 0.14, 2.9},
		{-1, -3, 0.12, 0.9},
		{4, 3, 0.08, 4.1},
		{-3, 4, 0.07, 5.2},
	}
	const twoPi = 2.0 * math.Pi
	pixels := make([]byte, size*size*4)
	for y := range size {
		v := (float64(y) + 0.5) / float64(size)
		for x := range size {
			u := (float64(x) + 0.5) / float64(size)
			var dhdu, dhdv float64
			for _, w := range waves {
				ang := twoPi*(w.kx*u+w.ky*v) + w.phase
				c := math.Cos(ang) * w.amp
				dhdu += c * w.kx
				dhdv += c * w.ky
			}
			nx := -dhdu
			ny := -dhdv
			nz := 1.0
			invL := 1.0 / math.Sqrt(nx*nx+ny*ny+nz*nz)
			nx *= invL
			ny *= invL
			nz *= invL

			off := (y*size + x) * 4
			pixels[off+0] = uint8(math.Round((nx*0.5 + 0.5) * 255.0))
			pixels[off+1] = uint8(math.Round((ny*0.5 + 0.5) * 255.0))
			pixels[off+2] = uint8(math.Round((nz*0.5 + 0.5) * 255.0))
			pixels[off+3] = 255
		}
	}
	return pixels
}

type waterBGKey struct {
	reflTex       *gpu.Texture
	sceneColorTex *gpu.Texture
	sceneDepthTex *gpu.Texture
	normalTex     *gpu.Texture
	normalSamp    *gpu.Sampler
}

// WaterPass renders real-time water surfaces combining planar reflections
// (with analytical sky/horizon fallback), Beer-Lambert depth absorption and
// normal-distorted underwater refraction, Schlick Fresnel blending, animated
// dual-scrolling procedural or custom normal ripples, GGX sun specular, and
// depth-based shoreline foam.
//
// Typical frame usage: call [WaterPass.BeginFrame] once per submitted frame
// (resets dynamic-offset uniform cursors and flushes retired bind groups and
// uniform buffers, optional for single-draw frames), then call
// [WaterPass.DrawWater] for each water surface mesh inside the active render
// pass.
//
// It uses fragment-only WGSL with zero compute or storage-buffer dependencies,
// running uniformly across desktop hardware, WebGL 2 / GLES 3.0
// (nsgotest.NoGPUCompute), and headless software GPU profiles in both
// standard-Z [0, 1] and reversed-Z [1, 0] depth modes.
type WaterPass struct {
	cx        *core.Scope
	baseScope *core.Scope
	drawScope *core.Scope
	dev       *gpu.Device
	label     string

	reversedZ       bool
	manualDepthTest bool
	retained        bool

	linearClampSamp  *gpu.Sampler
	nearestClampSamp *gpu.Sampler
	linearRepeatSamp *gpu.Sampler
	fallbackColorTex *gpu.Texture
	fallbackDepthTex *gpu.Texture
	procNormalTex    *gpu.Texture
	layout           *gpu.BindGroupLayout
	pipe             *gpu.Pipeline

	align          uint64
	drawStride     uint64
	drawBuf        *gpu.Buffer
	drawCap        int
	drawNext       int
	drawTrackID    uint64
	frameStarted   bool
	cachedBGs      map[waterBGKey]reflectorCachedBG
	retiredBGs     []reflectorCachedBG
	retiredBufs    []reflectorRetiredBuf
	retiredBytes   uint64
	retiredTrackID uint64
	trackedBase    trackedResourceSet

	scratch [waterUniformSize]byte
	closed  bool
}

// NewWaterPass creates a scope-owned real-time [WaterPass] on dev.
func NewWaterPass(cx *core.Scope, dev *gpu.Device, opts WaterPassOptions) (*WaterPass, error) {
	if err := opts.Validate(); err != nil {
		return nil, err
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidWater)
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}

	label := opts.Label
	if label == "" {
		label = "render3d.water"
	}
	colorFmt := opts.ColorFormat
	if colorFmt == gpu.FormatUndefined {
		colorFmt = dev.SurfaceFormat()
		if colorFmt == gpu.FormatUndefined {
			colorFmt = gpu.FormatRGBA8Unorm
		}
	}
	samples := int(opts.SampleCount)
	if samples == 0 {
		samples = 1
	}

	align := uint64(dev.Limits().MinUniformBufferAlignment)
	if align < 256 {
		align = 256
	}
	drawStride := ((waterUniformSize + align - 1) / align) * align

	baseScope := childScope(cx)
	w := &WaterPass{
		cx:              cx,
		baseScope:       baseScope,
		dev:             dev,
		label:           label,
		reversedZ:       opts.ReversedZ,
		manualDepthTest: opts.DepthFormat == gpu.FormatUndefined,
		retained:        opts.Retained,
		align:           align,
		drawStride:      drawStride,
		drawCap:         waterDrawInitialCap,
		cachedBGs:       make(map[waterBGKey]reflectorCachedBG, 4),
	}

	var err error
	fail := func(e error) (*WaterPass, error) {
		_ = w.Close()
		return nil, e
	}

	w.linearClampSamp, err = dev.CreateSampler(baseScope, gpu.SamplerDesc{
		Label:        label + ".linear_clamp",
		MinFilter:    gpu.FilterLinear,
		MagFilter:    gpu.FilterLinear,
		MipmapFilter: gpu.FilterNearest,
		AddressU:     gpu.AddressClampToEdge,
		AddressV:     gpu.AddressClampToEdge,
		AddressW:     gpu.AddressClampToEdge,
		Retained:     opts.Retained,
	})
	if err != nil {
		return fail(err)
	}
	w.nearestClampSamp, err = dev.CreateSampler(baseScope, gpu.SamplerDesc{
		Label:        label + ".nearest_clamp",
		MinFilter:    gpu.FilterNearest,
		MagFilter:    gpu.FilterNearest,
		MipmapFilter: gpu.FilterNearest,
		AddressU:     gpu.AddressClampToEdge,
		AddressV:     gpu.AddressClampToEdge,
		AddressW:     gpu.AddressClampToEdge,
		Retained:     opts.Retained,
	})
	if err != nil {
		return fail(err)
	}
	w.linearRepeatSamp, err = dev.CreateSampler(baseScope, gpu.SamplerDesc{
		Label:        label + ".linear_repeat",
		MinFilter:    gpu.FilterLinear,
		MagFilter:    gpu.FilterLinear,
		MipmapFilter: gpu.FilterNearest,
		AddressU:     gpu.AddressRepeat,
		AddressV:     gpu.AddressRepeat,
		AddressW:     gpu.AddressRepeat,
		Retained:     opts.Retained,
	})
	if err != nil {
		return fail(err)
	}

	// 1x1 fallback color texture (used when ReflectionTexture or SceneColor is nil).
	w.fallbackColorTex, err = dev.CreateTexture(baseScope, gpu.TextureDesc{
		Label:     label + ".fallback.color",
		Width:     1,
		Height:    1,
		MipLevels: 1,
		Format:    gpu.FormatRGBA8Unorm,
		Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
		Retained:  opts.Retained,
	})
	if err != nil {
		return fail(err)
	}
	black := [4]byte{0, 0, 0, 255}
	dev.WriteTextureMip(w.fallbackColorTex, 0, 0, black[:], 4)
	w.trackedBase.add(nil, GPUResource{
		Label:  label + ".fallback.color",
		Kind:   GPUResourceTexture,
		Bytes:  4,
		Format: gpu.FormatRGBA8Unorm.String(),
		Owner:  waterResourceOwner,
	})

	// 1x1 fallback depth texture so texture_depth_2d binding is always valid when SceneDepth is nil.
	w.fallbackDepthTex, err = dev.CreateTexture(baseScope, gpu.TextureDesc{
		Label:     label + ".fallback.depth",
		Width:     1,
		Height:    1,
		MipLevels: 1,
		Format:    gpu.FormatDepth32Float,
		Usage:     gpu.TextureRenderAttachment | gpu.TextureSampled,
		Retained:  opts.Retained,
	})
	if err != nil {
		return fail(err)
	}
	w.trackedBase.add(nil, GPUResource{
		Label:  label + ".fallback.depth",
		Kind:   GPUResourceTexture,
		Bytes:  4,
		Format: gpu.FormatDepth32Float.String(),
		Owner:  waterResourceOwner,
	})

	// 64x64 deterministic tileable procedural ripple normal map.
	w.procNormalTex, err = dev.CreateTexture(baseScope, gpu.TextureDesc{
		Label:     label + ".procedural_normal",
		Width:     waterProceduralNormSize,
		Height:    waterProceduralNormSize,
		MipLevels: 1,
		Format:    gpu.FormatRGBA8Unorm,
		Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
		Retained:  opts.Retained,
	})
	if err != nil {
		return fail(err)
	}
	normPixels := generateWaterNormalMap(waterProceduralNormSize)
	dev.WriteTextureMip(w.procNormalTex, 0, 0, normPixels, waterProceduralNormSize*4)
	w.trackedBase.add(nil, GPUResource{
		Label:  label + ".procedural_normal",
		Kind:   GPUResourceTexture,
		Bytes:  uint64(len(normPixels)),
		Format: gpu.FormatRGBA8Unorm.String(),
		Owner:  waterResourceOwner,
	})

	w.drawScope = childScope(cx)
	drawBytes := uint64(w.drawCap) * w.drawStride
	w.drawBuf, err = dev.CreateBuffer(w.drawScope, gpu.BufferDesc{
		Label:    label + ".draw.u",
		Size:     drawBytes,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Retained: opts.Retained,
	})
	if err != nil {
		return fail(err)
	}
	w.drawTrackID = trackGPUResource(nil, GPUResource{
		Label: label + ".draw.u",
		Kind:  GPUResourceBuffer,
		Bytes: drawBytes,
		Owner: waterResourceOwner,
	})

	w.layout, err = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
		Label: label + ".layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 5, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			{Binding: 6, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			{Binding: 7, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
		Retained: opts.Retained,
	})
	if err != nil {
		return fail(err)
	}

	mod, err := compileCachedWGSL(waterWGSL)
	if err != nil {
		return fail(fmt.Errorf("render3d: compile water shader: %w", err))
	}
	w.pipe, err = dev.CreatePipeline(baseScope, gpu.PipelineDesc{
		Label:         label + ".pipe",
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_water"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_water"},
		Layouts:       []*gpu.BindGroupLayout{w.layout},
		VertexBuffers: []gpu.VertexBufferLayout{MeshVertexLayout()},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
		DepthStencil:  DepthStencilState(opts.DepthFormat, opts.DepthWrite, opts.ReversedZ),
		Targets:       []gpu.ColorTargetState{{Format: colorFmt, Blend: gpu.BlendAlpha(), WriteMask: gpu.ColorWriteAll}},
		SampleCount:   samples,
		Retained:      opts.Retained,
	})
	if err != nil {
		return fail(err)
	}

	if cx != nil {
		cx.Cleanup(func() {
			_ = w.Close()
		})
	}
	return w, nil
}

// ReversedZ reports whether w is configured for reversed-Z [1, 0] depth.
func (w *WaterPass) ReversedZ() bool {
	if w == nil || w.closed {
		return false
	}
	return w.reversedZ
}

// Valid reports whether w is open and backed by a live GPU device.
func (w *WaterPass) Valid() bool {
	return w != nil && !w.closed && w.dev != nil && !w.dev.IsLost() && w.pipe.Valid()
}

func (w *WaterPass) retireBG(c reflectorCachedBG) {
	if c.bg == nil && c.owner == nil {
		return
	}
	w.retiredBGs = append(w.retiredBGs, c)
	if !w.frameStarted && len(w.retiredBGs) > waterUnframedRetiredCap {
		drop := len(w.retiredBGs) - waterUnframedRetiredCap
		for i := range drop {
			_ = w.retiredBGs[i].close()
		}
		copy(w.retiredBGs, w.retiredBGs[drop:])
		for i := len(w.retiredBGs) - drop; i < len(w.retiredBGs); i++ {
			w.retiredBGs[i] = reflectorCachedBG{}
		}
		w.retiredBGs = w.retiredBGs[:waterUnframedRetiredCap]
	}
}

func (w *WaterPass) retireAllCachedBGs() {
	for k, entry := range w.cachedBGs {
		w.retireBG(entry)
		delete(w.cachedBGs, k)
	}
}

func (w *WaterPass) pruneInvalidBGs() {
	for k, entry := range w.cachedBGs {
		if !k.reflTex.Valid() || !k.sceneColorTex.Valid() || !k.sceneDepthTex.Valid() ||
			!k.normalTex.Valid() || !k.normalSamp.Valid() || !entry.bg.Valid() {
			w.retireBG(entry)
			delete(w.cachedBGs, k)
		}
	}
}

func (w *WaterPass) retireDrawBuffer(buf *gpu.Buffer, scope *core.Scope, bytes uint64) {
	if buf == nil && scope == nil {
		return
	}
	w.retiredBufs = append(w.retiredBufs, reflectorRetiredBuf{buf: buf, scope: scope, bytes: bytes})
	w.retiredBytes += bytes
	if w.retiredTrackID == 0 {
		w.retiredTrackID = trackGPUResource(nil, GPUResource{
			Label: w.label + ".retired",
			Kind:  GPUResourceBuffer,
			Bytes: w.retiredBytes,
			Owner: waterResourceOwner,
		})
	} else {
		updateGPUResource(w.retiredTrackID, GPUResource{
			Label: w.label + ".retired",
			Kind:  GPUResourceBuffer,
			Bytes: w.retiredBytes,
			Owner: waterResourceOwner,
		})
	}
}

func (w *WaterPass) flushRetired() error {
	var err error
	for i := range w.retiredBGs {
		err = errors.Join(err, w.retiredBGs[i].close())
		w.retiredBGs[i] = reflectorCachedBG{}
	}
	w.retiredBGs = w.retiredBGs[:0]
	for i := range w.retiredBufs {
		rb := w.retiredBufs[i]
		if rb.buf != nil {
			err = errors.Join(err, rb.buf.Close())
		}
		disposeScope(rb.scope)
		w.retiredBufs[i] = reflectorRetiredBuf{}
	}
	w.retiredBufs = w.retiredBufs[:0]
	if w.retiredTrackID != 0 {
		untrackGPUResource(w.retiredTrackID)
		w.retiredTrackID = 0
	}
	w.retiredBytes = 0
	return err
}

// BeginFrame marks the start of a new frame: it resets dynamic-offset uniform
// cursors, prunes stale cached bind groups, and releases GPU resources retired
// on the previous frame.
func (w *WaterPass) BeginFrame() {
	if !w.Valid() {
		return
	}
	w.pruneInvalidBGs()
	_ = w.flushRetired()
	w.drawNext = 0
	w.frameStarted = true
}

func (w *WaterPass) allocDrawSlot() (uint64, error) {
	if w.drawNext >= w.drawCap {
		if !w.frameStarted {
			w.drawNext = 0
		} else {
			newCap := w.drawCap * 2
			newBytes := uint64(newCap) * w.drawStride
			newScope := childScope(w.cx)
			newBuf, err := w.dev.CreateBuffer(newScope, gpu.BufferDesc{
				Label:    w.label + ".draw.u",
				Size:     newBytes,
				Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
				Retained: w.retained,
			})
			if err != nil {
				disposeScope(newScope)
				return 0, err
			}
			oldBuf, oldScope, oldBytes := w.drawBuf, w.drawScope, uint64(w.drawCap)*w.drawStride
			w.drawBuf = newBuf
			w.drawScope = newScope
			w.drawCap = newCap
			updateGPUResource(w.drawTrackID, GPUResource{
				Label: w.label + ".draw.u",
				Kind:  GPUResourceBuffer,
				Bytes: newBytes,
				Owner: waterResourceOwner,
			})
			w.retireAllCachedBGs()
			w.retireDrawBuffer(oldBuf, oldScope, oldBytes)
		}
	}
	off := uint64(w.drawNext) * w.drawStride
	w.drawNext++
	return off, nil
}

func (w *WaterPass) checkReady() error {
	if w == nil || w.closed {
		return fmt.Errorf("%w: water pass is closed", ErrInvalidWater)
	}
	if w.dev == nil || w.dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if !w.pipe.Valid() {
		return fmt.Errorf("%w: water pass is not valid", ErrInvalidWater)
	}
	return nil
}

func (w *WaterPass) bindGroupFor(reflTex, sceneColorTex, sceneDepthTex, normalTex *gpu.Texture, normalSamp *gpu.Sampler) (*gpu.BindGroup, error) {
	key := waterBGKey{
		reflTex:       reflTex,
		sceneColorTex: sceneColorTex,
		sceneDepthTex: sceneDepthTex,
		normalTex:     normalTex,
		normalSamp:    normalSamp,
	}
	if entry, ok := w.cachedBGs[key]; ok {
		if entry.bg.Valid() {
			return entry.bg, nil
		}
		w.retireBG(entry)
		delete(w.cachedBGs, key)
	}
	w.pruneInvalidBGs()
	owner := childScope(w.cx)
	bg, err := w.dev.CreateBindGroupDesc(owner, gpu.BindGroupDesc{
		Label:  w.label + ".bg",
		Layout: w.layout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: w.drawBuf, Size: waterUniformSize},
			{Binding: 1, Texture: reflTex},
			{Binding: 2, Texture: sceneColorTex},
			{Binding: 3, Texture: sceneDepthTex},
			{Binding: 4, Texture: normalTex},
			{Binding: 5, Sampler: w.linearClampSamp},
			{Binding: 6, Sampler: w.nearestClampSamp},
			{Binding: 7, Sampler: normalSamp},
		},
	})
	if err != nil {
		disposeScope(owner)
		return nil, err
	}
	w.cachedBGs[key] = reflectorCachedBG{bg: bg, owner: owner}
	return bg, nil
}

// DrawWater draws mesh at worldMat as a real-time water surface inside pass.
func (w *WaterPass) DrawWater(
	pass *gpu.RenderPass,
	cam *scene3d.Camera,
	mesh *GPUMesh,
	worldMat math3d.Mat4,
	opts WaterOptions,
) error {
	if err := w.checkReady(); err != nil {
		return err
	}
	if pass == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil render pass"}
	}
	if cam == nil {
		return fmt.Errorf("%w: nil camera", ErrInvalidWater)
	}
	if mesh == nil || !mesh.Valid() {
		return fmt.Errorf("%w: invalid water mesh", ErrInvalidWater)
	}
	if err := opts.Validate(); err != nil {
		return err
	}

	normOpts := opts.normalized()
	if worldMat == (math3d.Mat4{}) {
		worldMat = math3d.Mat4Identity()
	}
	normalMat, ok := math3d.NormalMatrix(worldMat)
	if !ok {
		normalMat = math3d.Mat3Identity()
	}

	reflTex := w.fallbackColorTex
	hasRefl := float32(0)
	if normOpts.ReflectionTexture != nil {
		reflTex = normOpts.ReflectionTexture.Texture()
		hasRefl = 1
	}
	sceneColorTex := w.fallbackColorTex
	hasSceneColor := float32(0)
	if normOpts.SceneColor != nil {
		sceneColorTex = normOpts.SceneColor.Texture()
		hasSceneColor = 1
	}
	sceneDepthTex := w.fallbackDepthTex
	hasSceneDepth := float32(0)
	if normOpts.SceneDepth != nil {
		sceneDepthTex = normOpts.SceneDepth
		hasSceneDepth = 1
	}
	normalTex := w.procNormalTex
	if normOpts.NormalMap != nil {
		normalTex = normOpts.NormalMap.Texture()
	}
	normalSamp := w.linearRepeatSamp
	if normOpts.NormalSampler != nil {
		normalSamp = normOpts.NormalSampler.Sampler()
	}

	off, err := w.allocDrawSlot()
	if err != nil {
		return err
	}
	bg, err := w.bindGroupFor(reflTex, sceneColorTex, sceneDepthTex, normalTex, normalSamp)
	if err != nil {
		return err
	}

	camCopy := *cam
	if !camCopy.Projection.HasCustomMatrix {
		camCopy.Projection.ReversedZ = w.reversedZ
	}
	proj := camCopy.ProjMatrix()
	vp := camCopy.ViewProj()
	eye := camCopy.Eye()

	useMeshUV := float32(0)
	if normOpts.UseMeshUV {
		useMeshUV = 1
	}
	manualDepth := float32(0)
	if w.manualDepthTest {
		manualDepth = 1
	}

	buf := w.scratch[:]
	postPutMat4(buf, 0, vp)
	postPutMat4(buf, 64, proj)
	postPutMat4(buf, 128, worldMat)

	c0, c1, c2 := normalMat.Col(0), normalMat.Col(1), normalMat.Col(2)
	postPutFloat32(buf, 192, c0.X)
	postPutFloat32(buf, 196, c0.Y)
	postPutFloat32(buf, 200, c0.Z)
	postPutFloat32(buf, 204, 0)
	postPutFloat32(buf, 208, c1.X)
	postPutFloat32(buf, 212, c1.Y)
	postPutFloat32(buf, 216, c1.Z)
	postPutFloat32(buf, 220, 0)
	postPutFloat32(buf, 224, c2.X)
	postPutFloat32(buf, 228, c2.Y)
	postPutFloat32(buf, 232, c2.Z)
	postPutFloat32(buf, 236, 0)

	postPutFloat32(buf, 240, eye.X)
	postPutFloat32(buf, 244, eye.Y)
	postPutFloat32(buf, 248, eye.Z)
	postPutFloat32(buf, 252, eye.W)

	postPutFloat32(buf, 256, normOpts.ShallowColor.X)
	postPutFloat32(buf, 260, normOpts.ShallowColor.Y)
	postPutFloat32(buf, 264, normOpts.ShallowColor.Z)
	postPutFloat32(buf, 268, normOpts.AbsorptionDepth)

	postPutFloat32(buf, 272, normOpts.DeepColor.X)
	postPutFloat32(buf, 276, normOpts.DeepColor.Y)
	postPutFloat32(buf, 280, normOpts.DeepColor.Z)
	postPutFloat32(buf, 284, normOpts.Opacity)

	postPutFloat32(buf, 288, normOpts.SkyColor.X)
	postPutFloat32(buf, 292, normOpts.SkyColor.Y)
	postPutFloat32(buf, 296, normOpts.SkyColor.Z)
	postPutFloat32(buf, 300, normOpts.ReflectionStrength)

	postPutFloat32(buf, 304, normOpts.HorizonColor.X)
	postPutFloat32(buf, 308, normOpts.HorizonColor.Y)
	postPutFloat32(buf, 312, normOpts.HorizonColor.Z)
	postPutFloat32(buf, 316, normOpts.Roughness)

	postPutFloat32(buf, 320, normOpts.FresnelF0)
	postPutFloat32(buf, 324, normOpts.FresnelPower)
	postPutFloat32(buf, 328, normOpts.ReflectionDistortion)
	postPutFloat32(buf, 332, normOpts.RefractionDistortion)

	postPutFloat32(buf, 336, normOpts.Time)
	postPutFloat32(buf, 340, normOpts.WaveScale)
	postPutFloat32(buf, 344, normOpts.WaveSpeed)
	postPutFloat32(buf, 348, normOpts.WaveStrength)

	postPutFloat32(buf, 352, normOpts.FlowDirA.X)
	postPutFloat32(buf, 356, normOpts.FlowDirA.Y)
	postPutFloat32(buf, 360, normOpts.FlowDirB.X)
	postPutFloat32(buf, 364, normOpts.FlowDirB.Y)

	postPutFloat32(buf, 368, normOpts.SunDir.X)
	postPutFloat32(buf, 372, normOpts.SunDir.Y)
	postPutFloat32(buf, 376, normOpts.SunDir.Z)
	postPutFloat32(buf, 380, normOpts.SunIntensity)

	postPutFloat32(buf, 384, normOpts.SunColor.X)
	postPutFloat32(buf, 388, normOpts.SunColor.Y)
	postPutFloat32(buf, 392, normOpts.SunColor.Z)
	postPutFloat32(buf, 396, useMeshUV)

	postPutFloat32(buf, 400, normOpts.FoamColor.X)
	postPutFloat32(buf, 404, normOpts.FoamColor.Y)
	postPutFloat32(buf, 408, normOpts.FoamColor.Z)
	postPutFloat32(buf, 412, normOpts.FoamDepth)

	postPutFloat32(buf, 416, hasRefl)
	postPutFloat32(buf, 420, hasSceneColor)
	postPutFloat32(buf, 424, hasSceneDepth)
	postPutFloat32(buf, 428, normOpts.FoamIntensity)

	postPutFloat32(buf, 432, manualDepth)
	postPutFloat32(buf, 436, 0)
	postPutFloat32(buf, 440, 0)
	postPutFloat32(buf, 444, 0)

	w.dev.WriteBuffer(w.drawBuf, off, buf)
	pass.SetPipeline(w.pipe)
	pass.SetBindGroup(0, bg, uint32(off))
	mesh.Draw(pass)
	return nil
}

// Close releases all GPU resources owned by w and removes its entries from
// [Resources]. It is safe to call on a nil receiver or more than once.
func (w *WaterPass) Close() error {
	if w == nil || w.closed {
		return nil
	}
	w.closed = true

	var err error
	for k, entry := range w.cachedBGs {
		err = errors.Join(err, entry.close())
		delete(w.cachedBGs, k)
	}
	err = errors.Join(err, w.flushRetired())
	if w.drawTrackID != 0 {
		untrackGPUResource(w.drawTrackID)
		w.drawTrackID = 0
	}
	w.trackedBase.release()

	err = errors.Join(err, postCloseAll(
		w.drawBuf,
		w.pipe,
		w.layout,
		w.procNormalTex,
		w.fallbackDepthTex,
		w.fallbackColorTex,
		w.linearRepeatSamp,
		w.nearestClampSamp,
		w.linearClampSamp,
	))
	w.drawBuf = nil
	w.pipe = nil
	w.layout = nil
	w.procNormalTex = nil
	w.fallbackDepthTex = nil
	w.fallbackColorTex = nil
	w.linearRepeatSamp = nil
	w.nearestClampSamp = nil
	w.linearClampSamp = nil
	w.dev = nil

	disposeScope(w.drawScope)
	w.drawScope = nil
	disposeScope(w.baseScope)
	w.baseScope = nil
	return err
}
