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

// ErrInvalidPlanarReflection is wrapped by validation and runtime errors
// returned by [PlanarReflectionOptions.Validate], [ReflectorOptions.Validate],
// [NewPlanarReflectionPass], and [PlanarReflectionPass] methods.
var ErrInvalidPlanarReflection = errors.New("render3d: invalid planar reflection")

// Reflector is an alias for [PlanarReflectionPass].
type Reflector = PlanarReflectionPass

const (
	reflectorUniformSize          = 272
	reflectorDrawInitialCap       = 64
	reflectorUnframedRetiredCap   = 16
	planarReflectionResourceOwner = "planar_reflection"
)

const planarReflectorWGSL = `
struct ReflectorUniform {
	view_proj: mat4x4<f32>,
	model: mat4x4<f32>,
	normal_col0: vec4<f32>,
	normal_col1: vec4<f32>,
	normal_col2: vec4<f32>,
	eye: vec4<f32>,
	tint_reflectivity: vec4<f32>,  // rgb=tint, a=reflectivity
	base_color_opacity: vec4<f32>, // rgb=base_color, a=opacity
	params: vec4<f32>,             // x=roughness, y=roughness_fade, z=fresnel_power, w=fresnel_f0
	uv_distort: vec4<f32>,         // x=distortion, y=has_normal_map, z=normal_uv_scale.x, w=normal_uv_scale.y
	uv_offset: vec4<f32>,          // x=normal_uv_offset.x, y=normal_uv_offset.y
}

@group(0) @binding(0) var<uniform> u: ReflectorUniform;
@group(0) @binding(1) var refl_tex: texture_2d<f32>;
@group(0) @binding(2) var refl_samp: sampler;
@group(0) @binding(3) var normal_tex: texture_2d<f32>;
@group(0) @binding(4) var normal_samp: sampler;

struct ReflectorVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

struct ReflectorVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) proj_clip: vec4<f32>,
	@location(1) world_pos: vec3<f32>,
	@location(2) world_normal: vec3<f32>,
	@location(3) uv: vec2<f32>,
}

@vertex
fn vs_reflector(in: ReflectorVertexIn) -> ReflectorVertexOut {
	var out: ReflectorVertexOut;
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
fn fs_reflector(in: ReflectorVertexOut) -> @location(0) vec4<f32> {
	let inv_w = 1.0 / max(abs(in.proj_clip.w), 1e-6);
	let ndc_xy = in.proj_clip.xy * inv_w;
	// Screen-space projective UV matching top-left texture origin (+X right, +Y down).
	let base_uv = vec2<f32>(ndc_xy.x * 0.5 + 0.5, 0.5 - ndc_xy.y * 0.5);

	var N = normalize(in.world_normal);
	var uv_off = vec2<f32>(0.0, 0.0);
	if (u.uv_distort.y > 0.5 && u.uv_distort.x > 0.0) {
		let nuv = in.uv * u.uv_distort.zw + u.uv_offset.xy;
		let ns = textureSampleLevel(normal_tex, normal_samp, nuv, 0.0).xyz * 2.0 - vec3<f32>(1.0, 1.0, 1.0);
		uv_off = ns.xy * u.uv_distort.x;

		// Build orthonormal tangent frame from N for Fresnel normal perturbation.
		var ref_axis = vec3<f32>(1.0, 0.0, 0.0);
		if (abs(N.x) > 0.9) {
			ref_axis = vec3<f32>(0.0, 0.0, 1.0);
		}
		let T = normalize(cross(ref_axis, N));
		let B = cross(N, T);
		let pert = min(u.uv_distort.x * 8.0, 1.0);
		N = normalize(N + (T * ns.x + B * ns.y) * pert);
	}

	let lo = vec2<f32>(0.001, 0.001);
	let hi = vec2<f32>(0.999, 0.999);
	let sample_uv = clamp(base_uv + uv_off, lo, hi);

	let roughness = u.params.x;
	var refl_rgb = textureSampleLevel(refl_tex, refl_samp, sample_uv, 0.0).rgb;
	if (roughness > 0.02) {
		let r = min(roughness * 0.015, 0.015);
		let c1 = textureSampleLevel(refl_tex, refl_samp, clamp(sample_uv + vec2<f32>(r, 0.0), lo, hi), 0.0).rgb;
		let c2 = textureSampleLevel(refl_tex, refl_samp, clamp(sample_uv - vec2<f32>(r, 0.0), lo, hi), 0.0).rgb;
		let c3 = textureSampleLevel(refl_tex, refl_samp, clamp(sample_uv + vec2<f32>(0.0, r), lo, hi), 0.0).rgb;
		let c4 = textureSampleLevel(refl_tex, refl_samp, clamp(sample_uv - vec2<f32>(0.0, r), lo, hi), 0.0).rgb;
		refl_rgb = refl_rgb * 0.4 + (c1 + c2 + c3 + c4) * 0.15;
	}

	let v_raw = u.eye.xyz - in.world_pos * u.eye.w;
	var V = vec3<f32>(0.0, 1.0, 0.0);
	if (dot(v_raw, v_raw) > 1e-10) {
		V = normalize(v_raw);
	}
	let ndotv = clamp(dot(N, V), 0.0, 1.0);

	var fresnel: f32 = 1.0;
	let f_pow = u.params.z;
	if (f_pow > 0.0) {
		let f0 = u.params.w;
		let om = 1.0 - ndotv;
		let f_term = select(0.0, pow(max(om, 1e-6), f_pow), om > 1e-6);
		fresnel = clamp(f0 + (1.0 - f0) * f_term, 0.0, 1.0);
	}

	let rough_atten = clamp(1.0 - roughness * u.params.y, 0.0, 1.0);
	let weight = clamp(u.tint_reflectivity.a * fresnel * rough_atten, 0.0, 1.0);
	let out_rgb = mix(u.base_color_opacity.rgb, refl_rgb * u.tint_reflectivity.rgb, weight);
	return vec4<f32>(out_rgb, u.base_color_opacity.a);
}
`

// PlanarReflectionOptions configures [NewPlanarReflectionPass].
type PlanarReflectionOptions struct {
	// Label names GPU resources and passes in capture tools (defaults to "render3d.planar_reflection").
	Label string
	// Width and Height specify the main viewport dimensions in pixels (required > 0).
	Width  uint32
	Height uint32
	// Scale scales the offscreen reflection RenderTexture dimensions relative to Width x Height
	// in (0, 1]. Zero defaults to 1.0 (use 0.5 for half-resolution reflections).
	Scale float32
	// ColorFormat sets the offscreen reflection target color format and default reflector pass
	// color format. Zero defaults to dev.SurfaceFormat() (or FormatRGBA8Unorm).
	ColorFormat gpu.TextureFormat
	// DepthFormat sets the offscreen reflection target depth attachment format.
	// Zero defaults to FormatDepth32Float when ReversedZ is true, otherwise FormatDepth24Plus.
	DepthFormat gpu.TextureFormat
	// MainColorFormat optionally overrides the color target format of the main pass where
	// [PlanarReflectionPass.DrawReflector] renders. Zero defaults to ColorFormat.
	MainColorFormat gpu.TextureFormat
	// MainDepthFormat optionally overrides the depth attachment format of the main pass where
	// [PlanarReflectionPass.DrawReflector] renders. Zero defaults to DepthFormat unless NoMainDepth is true.
	MainDepthFormat gpu.TextureFormat
	// NoMainDepth disables depth testing in the DrawReflector pipeline when the main pass
	// has no depth attachment.
	NoMainDepth bool
	// SampleCount sets the MSAA sample count of the offscreen reflection target (0 or 1 = single-sampled; 4 = 4x MSAA).
	SampleCount uint32
	// MainSampleCount sets the MSAA sample count of the main pass where DrawReflector renders (0 or 1 = single-sampled; 2 or 4 = MSAA).
	MainSampleCount uint32
	// ReversedZ selects reversed-Z [1, 0] depth clearing (0.0) and comparison (CompareGreater)
	// for both the offscreen reflection target and the DrawReflector pipeline.
	ReversedZ bool
	// ClipBias optionally offsets the oblique clip plane along its normal in world units
	// (positive clips slightly into the visible side; negative adds a small margin behind the mirror
	// to suppress water/mirror intersection seams). The reflection matrix itself stays on the exact plane.
	ClipBias float32
	// Retained opts GPU resources into automatic recreation after device loss.
	Retained bool
}

// Validate checks that every field of o is finite and within its valid range.
// Every error wraps [ErrInvalidPlanarReflection].
func (o PlanarReflectionOptions) Validate() error {
	if o.Width == 0 || o.Height == 0 {
		return fmt.Errorf("%w: dimensions %dx%d must be positive", ErrInvalidPlanarReflection, o.Width, o.Height)
	}
	if o.Scale != 0 && (!finite(o.Scale) || o.Scale <= 0 || o.Scale > 1) {
		return fmt.Errorf("%w: scale %v must be 0 or in (0, 1]", ErrInvalidPlanarReflection, o.Scale)
	}
	if o.ColorFormat != gpu.FormatUndefined && (o.ColorFormat.IsDepthStencil() || o.ColorFormat.IsCompressed()) {
		return fmt.Errorf("%w: unsupported reflection ColorFormat %s", ErrInvalidPlanarReflection, o.ColorFormat)
	}
	if o.DepthFormat != gpu.FormatUndefined && !o.DepthFormat.IsDepthStencil() {
		return fmt.Errorf("%w: DepthFormat %s must be a depth/stencil format", ErrInvalidPlanarReflection, o.DepthFormat)
	}
	if o.MainColorFormat != gpu.FormatUndefined && (o.MainColorFormat.IsDepthStencil() || o.MainColorFormat.IsCompressed()) {
		return fmt.Errorf("%w: unsupported MainColorFormat %s", ErrInvalidPlanarReflection, o.MainColorFormat)
	}
	if !o.NoMainDepth && o.MainDepthFormat != gpu.FormatUndefined && !o.MainDepthFormat.IsDepthStencil() {
		return fmt.Errorf("%w: MainDepthFormat %s must be a depth/stencil format", ErrInvalidPlanarReflection, o.MainDepthFormat)
	}
	if o.SampleCount != 0 && o.SampleCount != 1 && o.SampleCount != 4 {
		return fmt.Errorf("%w: reflection SampleCount %d must be 0, 1, or 4", ErrInvalidPlanarReflection, o.SampleCount)
	}
	if o.MainSampleCount != 0 && o.MainSampleCount != 1 && o.MainSampleCount != 2 && o.MainSampleCount != 4 {
		return fmt.Errorf("%w: MainSampleCount %d must be 0, 1, 2, or 4", ErrInvalidPlanarReflection, o.MainSampleCount)
	}
	if !finite(o.ClipBias) {
		return fmt.Errorf("%w: ClipBias %v must be finite", ErrInvalidPlanarReflection, o.ClipBias)
	}
	return nil
}

// ReflectorOptions configures one surface draw recorded by [PlanarReflectionPass.DrawReflector].
type ReflectorOptions struct {
	// Tint multiplies the sampled planar reflection RGB color. Zero defaults to white (1, 1, 1).
	Tint math3d.Vec3
	// BaseColor is the backing surface RGB color blended when Reflectivity, Fresnel, or
	// RoughnessFade reduces the reflection contribution.
	BaseColor math3d.Vec3
	// Reflectivity scales reflection intensity in [0, 1]. Zero defaults to 1.0 when BaseColor is zero.
	Reflectivity float32
	// Roughness in [0, 1] softens the sampled reflection and feeds RoughnessFade attenuation.
	Roughness float32
	// RoughnessFade scales how strongly Roughness attenuates reflection visibility (0 disables fade; 1 fades to 0 at Roughness == 1).
	RoughnessFade float32
	// FresnelPower sets the Schlick Fresnel exponent (> 0 enables grazing-angle boost, e.g. 5.0; 0 keeps flat-mirror uniform reflectance).
	FresnelPower float32
	// FresnelF0 is the normal-incidence reflectance in [0, 1] when FresnelPower > 0 (zero defaults to 0.04).
	FresnelF0 float32
	// Distortion scales tangent-space NormalMap XY perturbation of projective reflection UVs (0 disables distortion).
	Distortion float32
	// NormalMap optionally supplies a tangent-space normal map for surface distortion.
	NormalMap *GPUTexture
	// NormalSampler optionally samples NormalMap (nil uses the pass's linear-repeat sampler).
	NormalSampler *GPUSampler
	// NormalUVScale tiles NormalMap UVs (zero defaults to (1, 1)).
	NormalUVScale math3d.Vec2
	// NormalUVOffset scrolls NormalMap UVs.
	NormalUVOffset math3d.Vec2
	// Opacity sets output alpha in [0, 1] (zero defaults to 1.0 unless PreserveZeros is true).
	Opacity float32
	// PreserveZeros keeps explicit zero values for Tint, Reflectivity, FresnelF0, and Opacity
	// instead of replacing them with flat-mirror defaults during normalization.
	PreserveZeros bool
}

// DefaultReflectorOptions returns clean flat-mirror defaults for [PlanarReflectionPass.DrawReflector]:
// white tint, full reflectivity (1.0), zero roughness/distortion, and opaque alpha (1.0).
func DefaultReflectorOptions() ReflectorOptions {
	return ReflectorOptions{
		Tint:          math3d.Vec3One(),
		Reflectivity:  1.0,
		FresnelF0:     0.04,
		NormalUVScale: math3d.Vec2One(),
		Opacity:       1.0,
	}
}

// Validate checks that every field of o is finite and within its valid range.
// Every error wraps [ErrInvalidPlanarReflection].
func (o ReflectorOptions) Validate() error {
	for _, v := range [...]float32{o.Tint.X, o.Tint.Y, o.Tint.Z} {
		if !finite(v) || v < 0 {
			return fmt.Errorf("%w: Tint %v must be finite and >= 0", ErrInvalidPlanarReflection, o.Tint)
		}
	}
	for _, v := range [...]float32{o.BaseColor.X, o.BaseColor.Y, o.BaseColor.Z} {
		if !finite(v) || v < 0 {
			return fmt.Errorf("%w: BaseColor %v must be finite and >= 0", ErrInvalidPlanarReflection, o.BaseColor)
		}
	}
	if !finite(o.Reflectivity) || o.Reflectivity < 0 || o.Reflectivity > 1 {
		return fmt.Errorf("%w: Reflectivity %v must be in [0, 1]", ErrInvalidPlanarReflection, o.Reflectivity)
	}
	if !finite(o.Roughness) || o.Roughness < 0 || o.Roughness > 1 {
		return fmt.Errorf("%w: Roughness %v must be in [0, 1]", ErrInvalidPlanarReflection, o.Roughness)
	}
	if !finite(o.RoughnessFade) || o.RoughnessFade < 0 {
		return fmt.Errorf("%w: RoughnessFade %v must be finite and >= 0", ErrInvalidPlanarReflection, o.RoughnessFade)
	}
	if !finite(o.FresnelPower) || o.FresnelPower < 0 {
		return fmt.Errorf("%w: FresnelPower %v must be finite and >= 0", ErrInvalidPlanarReflection, o.FresnelPower)
	}
	if !finite(o.FresnelF0) || o.FresnelF0 < 0 || o.FresnelF0 > 1 {
		return fmt.Errorf("%w: FresnelF0 %v must be in [0, 1]", ErrInvalidPlanarReflection, o.FresnelF0)
	}
	if !finite(o.Distortion) || o.Distortion < 0 {
		return fmt.Errorf("%w: Distortion %v must be finite and >= 0", ErrInvalidPlanarReflection, o.Distortion)
	}
	if !finite(o.NormalUVScale.X) || !finite(o.NormalUVScale.Y) || !finite(o.NormalUVOffset.X) || !finite(o.NormalUVOffset.Y) {
		return fmt.Errorf("%w: normal UV scale/offset must be finite", ErrInvalidPlanarReflection)
	}
	if !finite(o.Opacity) || o.Opacity < 0 || o.Opacity > 1 {
		return fmt.Errorf("%w: Opacity %v must be in [0, 1]", ErrInvalidPlanarReflection, o.Opacity)
	}
	if err := validateSampled2DColorTexture(ErrInvalidPlanarReflection, "NormalMap", o.NormalMap); err != nil {
		return err
	}
	if o.NormalSampler != nil && !o.NormalSampler.Valid() {
		return fmt.Errorf("%w: NormalSampler is not valid", ErrInvalidPlanarReflection)
	}
	return nil
}

func validateSampled2DColorTexture(errSentinel error, name string, gt *GPUTexture) error {
	if gt == nil {
		return nil
	}
	if !gt.Valid() {
		return fmt.Errorf("%w: %s is not valid", errSentinel, name)
	}
	tex := gt.Texture()
	if tex == nil || !tex.Valid() {
		return fmt.Errorf("%w: %s texture is not valid", errSentinel, name)
	}
	td := tex.Desc()
	if td.Usage&gpu.TextureSampled == 0 {
		return fmt.Errorf("%w: %s must have TextureSampled usage", errSentinel, name)
	}
	if td.SampleCount > 1 {
		return fmt.Errorf("%w: %s must be single-sampled (got SampleCount=%d)", errSentinel, name, td.SampleCount)
	}
	if td.Dimension != 0 && td.Dimension != gpu.Dim2D {
		return fmt.Errorf("%w: %s must be a 2D texture (got %v)", errSentinel, name, td.Dimension)
	}
	if td.Layers > 1 {
		return fmt.Errorf("%w: %s must have a single array layer (got %d)", errSentinel, name, td.Layers)
	}
	if td.Format.IsDepthStencil() {
		return fmt.Errorf("%w: %s must be a color texture (got depth/stencil format %s)", errSentinel, name, td.Format)
	}
	return nil
}

func validateSampled2DDepthTexture(errSentinel error, name string, tex *gpu.Texture) error {
	if tex == nil {
		return nil
	}
	if !tex.Valid() {
		return fmt.Errorf("%w: %s is not valid", errSentinel, name)
	}
	td := tex.Desc()
	if !td.Format.IsDepthStencil() || td.Usage&gpu.TextureSampled == 0 {
		return fmt.Errorf("%w: %s must be a sampleable depth texture", errSentinel, name)
	}
	if td.SampleCount > 1 {
		return fmt.Errorf("%w: %s must be single-sampled (got SampleCount=%d)", errSentinel, name, td.SampleCount)
	}
	if td.Dimension != 0 && td.Dimension != gpu.Dim2D {
		return fmt.Errorf("%w: %s must be a 2D texture (got %v)", errSentinel, name, td.Dimension)
	}
	if td.Layers > 1 {
		return fmt.Errorf("%w: %s must have a single array layer (got %d)", errSentinel, name, td.Layers)
	}
	return nil
}

func (o ReflectorOptions) normalized() ReflectorOptions {
	if !o.PreserveZeros {
		if o.Tint == (math3d.Vec3{}) {
			o.Tint = math3d.Vec3One()
		}
		if o.Reflectivity == 0 && o.BaseColor == (math3d.Vec3{}) {
			o.Reflectivity = 1.0
		}
		if o.FresnelPower > 0 && o.FresnelF0 == 0 {
			o.FresnelF0 = 0.04
		}
		if o.Opacity == 0 {
			o.Opacity = 1.0
		}
	}
	if o.NormalUVScale == (math3d.Vec2{}) {
		o.NormalUVScale = math3d.Vec2One()
	}
	return o
}

type reflectorBGKey struct {
	reflTex    *gpu.Texture
	normalTex  *gpu.Texture
	normalSamp *gpu.Sampler
}

type reflectorCachedBG struct {
	bg    *gpu.BindGroup
	owner *core.Scope
}

func (c *reflectorCachedBG) close() error {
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

type reflectorRetiredBuf struct {
	buf   *gpu.Buffer
	scope *core.Scope
	bytes uint64
}

// PlanarReflectionPass manages an offscreen planar reflection target, a reflected
// [*CameraBuffer] with Lengyel oblique near-plane clipping, inverted front-face
// culling metadata ([PlanarReflectionPass.ReflectionCullMode]), and a built-in
// projective reflector surface pipeline ([PlanarReflectionPass.DrawReflector]).
//
// Typical frame usage:
//  1. Call [PlanarReflectionPass.BeginFrame] once per submitted frame (optional for single-draw frames).
//  2. Call [PlanarReflectionPass.BeginReflectionPass] with the main camera and world-space mirror plane.
//     Render above-plane scene geometry binding [PlanarReflectionPass.CameraBuffer] at [CameraGroup]
//     with pipelines configured using [PlanarReflectionPass.ReflectionCullMode] ([gpu.CullFront]),
//     then end the reflection pass.
//  3. In the main render pass, call [PlanarReflectionPass.DrawReflector] on the mirror/floor mesh,
//     or pass [PlanarReflectionPass.ReflectionTexture] to [WaterPass.DrawWater].
type PlanarReflectionPass struct {
	cx        *core.Scope
	baseScope *core.Scope
	drawScope *core.Scope
	dev       *gpu.Device
	label     string

	width       uint32
	height      uint32
	scale       float32
	colorFormat gpu.TextureFormat
	depthFormat gpu.TextureFormat
	reversedZ   bool
	clipBias    float32
	retained    bool

	rt         *RenderTexture
	camBuf     *CameraBuffer
	reflCam    scene3d.ReflectedCamera
	hasReflCam bool

	linearClampSamp  *gpu.Sampler
	linearRepeatSamp *gpu.Sampler
	fallbackNormTex  *gpu.Texture
	layout           *gpu.BindGroupLayout
	pipe             *gpu.Pipeline

	align          uint64
	drawStride     uint64
	drawBuf        *gpu.Buffer
	drawCap        int
	drawNext       int
	drawTrackID    uint64
	frameStarted   bool
	cachedBGs      map[reflectorBGKey]reflectorCachedBG
	retiredBGs     []reflectorCachedBG
	retiredBufs    []reflectorRetiredBuf
	retiredBytes   uint64
	retiredTrackID uint64
	trackedBase    trackedResourceSet

	scratch [reflectorUniformSize]byte
	closed  bool
}

func planarScaledDim(v uint32, scale float32) uint32 {
	d := uint32(math.Round(float64(v) * float64(scale)))
	if d < 1 {
		return 1
	}
	return d
}

// NewPlanarReflectionPass creates a scope-owned [PlanarReflectionPass] on dev.
func NewPlanarReflectionPass(cx *core.Scope, dev *gpu.Device, opts PlanarReflectionOptions) (*PlanarReflectionPass, error) {
	if err := opts.Validate(); err != nil {
		return nil, err
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidPlanarReflection)
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}

	label := opts.Label
	if label == "" {
		label = "render3d.planar_reflection"
	}
	scale := opts.Scale
	if scale == 0 {
		scale = 1
	}
	colorFmt := opts.ColorFormat
	if colorFmt == gpu.FormatUndefined {
		colorFmt = dev.SurfaceFormat()
		if colorFmt == gpu.FormatUndefined {
			colorFmt = gpu.FormatRGBA8Unorm
		}
	}
	if !samplerReadsFormat(dev, colorFmt) {
		return nil, gpu.Error{Code: gpu.ErrUnsupported, Message: fmt.Sprintf("render3d: samplers on this device cannot read planar reflection color format %s", colorFmt)}
	}
	depthFmt := opts.DepthFormat
	if depthFmt == gpu.FormatUndefined {
		if opts.ReversedZ {
			depthFmt = gpu.FormatDepth32Float
		} else {
			depthFmt = gpu.FormatDepth24Plus
		}
	}
	mainColorFmt := opts.MainColorFormat
	if mainColorFmt == gpu.FormatUndefined {
		mainColorFmt = colorFmt
	}
	mainDepthFmt := opts.MainDepthFormat
	if opts.NoMainDepth {
		mainDepthFmt = gpu.FormatUndefined
	} else if mainDepthFmt == gpu.FormatUndefined {
		mainDepthFmt = depthFmt
	}
	samples := int(opts.SampleCount)
	if samples == 0 {
		samples = 1
	}
	mainSamples := int(opts.MainSampleCount)
	if mainSamples == 0 {
		mainSamples = 1
	}

	align := uint64(dev.Limits().MinUniformBufferAlignment)
	if align < 256 {
		align = 256
	}
	drawStride := ((reflectorUniformSize + align - 1) / align) * align

	baseScope := childScope(cx)
	p := &PlanarReflectionPass{
		cx:          cx,
		baseScope:   baseScope,
		dev:         dev,
		label:       label,
		width:       opts.Width,
		height:      opts.Height,
		scale:       scale,
		colorFormat: colorFmt,
		depthFormat: depthFmt,
		reversedZ:   opts.ReversedZ,
		clipBias:    opts.ClipBias,
		retained:    opts.Retained,
		align:       align,
		drawStride:  drawStride,
		drawCap:     reflectorDrawInitialCap,
		cachedBGs:   make(map[reflectorBGKey]reflectorCachedBG, 4),
	}

	var err error
	fail := func(e error) (*PlanarReflectionPass, error) {
		_ = p.Close()
		return nil, e
	}

	reflW := planarScaledDim(opts.Width, scale)
	reflH := planarScaledDim(opts.Height, scale)
	p.rt, err = NewRenderTexture(baseScope, dev, RenderTextureDesc{
		Label:       label + ".target",
		Width:       reflW,
		Height:      reflH,
		ColorFormat: colorFmt,
		DepthFormat: depthFmt,
		SampleCount: samples,
		Retained:    opts.Retained,
	})
	if err != nil {
		return fail(err)
	}

	p.camBuf, err = NewCameraBuffer(baseScope, dev)
	if err != nil {
		return fail(err)
	}

	p.linearClampSamp, err = dev.CreateSampler(baseScope, gpu.SamplerDesc{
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
	p.linearRepeatSamp, err = dev.CreateSampler(baseScope, gpu.SamplerDesc{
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

	// 1x1 flat tangent-space normal (0, 0, 1) -> (128, 128, 255, 255).
	p.fallbackNormTex, err = dev.CreateTexture(baseScope, gpu.TextureDesc{
		Label:     label + ".fallback.normal",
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
	flatNorm := [4]byte{128, 128, 255, 255}
	dev.WriteTextureMip(p.fallbackNormTex, 0, 0, flatNorm[:], 4)
	p.trackedBase.add(nil, GPUResource{
		Label:  label + ".fallback.normal",
		Kind:   GPUResourceTexture,
		Bytes:  4,
		Format: gpu.FormatRGBA8Unorm.String(),
		Owner:  planarReflectionResourceOwner,
	})

	p.drawScope = childScope(cx)
	drawBytes := uint64(p.drawCap) * p.drawStride
	p.drawBuf, err = dev.CreateBuffer(p.drawScope, gpu.BufferDesc{
		Label:    label + ".draw.u",
		Size:     drawBytes,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Retained: opts.Retained,
	})
	if err != nil {
		return fail(err)
	}
	p.drawTrackID = trackGPUResource(nil, GPUResource{
		Label: label + ".draw.u",
		Kind:  GPUResourceBuffer,
		Bytes: drawBytes,
		Owner: planarReflectionResourceOwner,
	})

	p.layout, err = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
		Label: label + ".reflector.layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
		Retained: opts.Retained,
	})
	if err != nil {
		return fail(err)
	}

	mod, err := compileCachedWGSL(planarReflectorWGSL)
	if err != nil {
		return fail(fmt.Errorf("render3d: compile planar reflector shader: %w", err))
	}
	p.pipe, err = dev.CreatePipeline(baseScope, gpu.PipelineDesc{
		Label:         label + ".reflector.pipe",
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_reflector"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_reflector"},
		Layouts:       []*gpu.BindGroupLayout{p.layout},
		VertexBuffers: []gpu.VertexBufferLayout{MeshVertexLayout()},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
		DepthStencil:  DepthStencilState(mainDepthFmt, true, opts.ReversedZ),
		Targets:       []gpu.ColorTargetState{{Format: mainColorFmt, Blend: gpu.BlendAlpha(), WriteMask: gpu.ColorWriteAll}},
		SampleCount:   mainSamples,
		Retained:      opts.Retained,
	})
	if err != nil {
		return fail(err)
	}

	if cx != nil {
		cx.Cleanup(func() {
			_ = p.Close()
		})
	}
	return p, nil
}

// ReflectionCullMode returns the face culling mode pipelines should use while
// rendering into the reflection pass ([gpu.CullFront]). Because planar
// reflection has determinant -1, front- and back-face winding is reversed in
// the reflection pass while the main pass keeps standard [gpu.CullBack].
func (p *PlanarReflectionPass) ReflectionCullMode() gpu.CullMode {
	return gpu.CullFront
}

// CameraBuffer returns the reflected camera [*CameraBuffer] uploaded by
// [PlanarReflectionPass.BeginReflectionPass], ready to bind at [CameraGroup].
func (p *PlanarReflectionPass) CameraBuffer() *CameraBuffer {
	if p == nil || p.closed {
		return nil
	}
	return p.camBuf
}

// ReflectedCamera returns the reflected camera computed by the most recent
// successful [PlanarReflectionPass.BeginReflectionPass] call, and whether one
// is currently active.
func (p *PlanarReflectionPass) ReflectedCamera() (scene3d.ReflectedCamera, bool) {
	if p == nil || p.closed || !p.hasReflCam {
		return scene3d.ReflectedCamera{}, false
	}
	return p.reflCam, true
}

// ReflectionTarget returns the offscreen reflection [*RenderTexture], or nil when closed.
func (p *PlanarReflectionPass) ReflectionTarget() *RenderTexture {
	if p == nil || p.closed {
		return nil
	}
	return p.rt
}

// ReflectionTexture returns the sampleable [*GPUTexture] of the offscreen reflection target, or nil when closed.
func (p *PlanarReflectionPass) ReflectionTexture() *GPUTexture {
	if p == nil || p.closed || p.rt == nil {
		return nil
	}
	return p.rt.GPUTexture()
}

// Width returns the configured main viewport width in pixels.
func (p *PlanarReflectionPass) Width() uint32 {
	if p == nil || p.closed {
		return 0
	}
	return p.width
}

// Height returns the configured main viewport height in pixels.
func (p *PlanarReflectionPass) Height() uint32 {
	if p == nil || p.closed {
		return 0
	}
	return p.height
}

// ReflectionWidth returns the offscreen reflection target width in pixels (scaled by Scale).
func (p *PlanarReflectionPass) ReflectionWidth() uint32 {
	if p == nil || p.closed || p.rt == nil {
		return 0
	}
	return p.rt.Width()
}

// ReflectionHeight returns the offscreen reflection target height in pixels (scaled by Scale).
func (p *PlanarReflectionPass) ReflectionHeight() uint32 {
	if p == nil || p.closed || p.rt == nil {
		return 0
	}
	return p.rt.Height()
}

// Scale returns the configured offscreen reflection resolution scale in (0, 1].
func (p *PlanarReflectionPass) Scale() float32 {
	if p == nil || p.closed {
		return 0
	}
	return p.scale
}

// ReversedZ reports whether p uses reversed-Z [1, 0] depth.
func (p *PlanarReflectionPass) ReversedZ() bool {
	if p == nil || p.closed {
		return false
	}
	return p.reversedZ
}

// Valid reports whether p is open and its GPU resources are backed by a live device.
func (p *PlanarReflectionPass) Valid() bool {
	return p != nil && !p.closed && p.dev != nil && !p.dev.IsLost() && p.rt.Valid() && p.pipe.Valid()
}

func (p *PlanarReflectionPass) retireBG(c reflectorCachedBG) {
	if c.bg == nil && c.owner == nil {
		return
	}
	p.retiredBGs = append(p.retiredBGs, c)
	if !p.frameStarted && len(p.retiredBGs) > reflectorUnframedRetiredCap {
		drop := len(p.retiredBGs) - reflectorUnframedRetiredCap
		for i := range drop {
			_ = p.retiredBGs[i].close()
		}
		copy(p.retiredBGs, p.retiredBGs[drop:])
		for i := len(p.retiredBGs) - drop; i < len(p.retiredBGs); i++ {
			p.retiredBGs[i] = reflectorCachedBG{}
		}
		p.retiredBGs = p.retiredBGs[:reflectorUnframedRetiredCap]
	}
}

func (p *PlanarReflectionPass) retireAllCachedBGs() {
	for k, entry := range p.cachedBGs {
		p.retireBG(entry)
		delete(p.cachedBGs, k)
	}
}

func (p *PlanarReflectionPass) pruneInvalidBGs() {
	for k, entry := range p.cachedBGs {
		if !k.reflTex.Valid() || !k.normalTex.Valid() || !k.normalSamp.Valid() || !entry.bg.Valid() {
			p.retireBG(entry)
			delete(p.cachedBGs, k)
		}
	}
}

func (p *PlanarReflectionPass) retireDrawBuffer(buf *gpu.Buffer, scope *core.Scope, bytes uint64) {
	if buf == nil && scope == nil {
		return
	}
	p.retiredBufs = append(p.retiredBufs, reflectorRetiredBuf{buf: buf, scope: scope, bytes: bytes})
	p.retiredBytes += bytes
	if p.retiredTrackID == 0 {
		p.retiredTrackID = trackGPUResource(nil, GPUResource{
			Label: p.label + ".retired",
			Kind:  GPUResourceBuffer,
			Bytes: p.retiredBytes,
			Owner: planarReflectionResourceOwner,
		})
	} else {
		updateGPUResource(p.retiredTrackID, GPUResource{
			Label: p.label + ".retired",
			Kind:  GPUResourceBuffer,
			Bytes: p.retiredBytes,
			Owner: planarReflectionResourceOwner,
		})
	}
}

func (p *PlanarReflectionPass) flushRetired() error {
	var err error
	for i := range p.retiredBGs {
		err = errors.Join(err, p.retiredBGs[i].close())
		p.retiredBGs[i] = reflectorCachedBG{}
	}
	p.retiredBGs = p.retiredBGs[:0]
	for i := range p.retiredBufs {
		rb := p.retiredBufs[i]
		if rb.buf != nil {
			err = errors.Join(err, rb.buf.Close())
		}
		disposeScope(rb.scope)
		p.retiredBufs[i] = reflectorRetiredBuf{}
	}
	p.retiredBufs = p.retiredBufs[:0]
	if p.retiredTrackID != 0 {
		untrackGPUResource(p.retiredTrackID)
		p.retiredTrackID = 0
	}
	p.retiredBytes = 0
	return err
}

// BeginFrame marks the start of a new frame: it resets dynamic-offset uniform
// cursors, prunes invalid cached bind groups, and releases GPU resources
// retired on the previous frame.
func (p *PlanarReflectionPass) BeginFrame() {
	if !p.Valid() {
		return
	}
	p.pruneInvalidBGs()
	_ = p.flushRetired()
	p.drawNext = 0
	p.frameStarted = true
}

func (p *PlanarReflectionPass) checkReady() error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: planar reflection pass is closed", ErrInvalidPlanarReflection)
	}
	if p.dev == nil || p.dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if !p.rt.Valid() || !p.pipe.Valid() {
		return fmt.Errorf("%w: planar reflection pass is not valid", ErrInvalidPlanarReflection)
	}
	return nil
}

// Resize reallocates the offscreen reflection target to match a new main
// viewport size (width x height, scaled by Scale). If the scaled dimensions are
// unchanged and the target is valid, Resize is a no-op and returns (false, nil).
func (p *PlanarReflectionPass) Resize(dev *gpu.Device, width, height uint32) (bool, error) {
	if err := p.checkReady(); err != nil {
		return false, err
	}
	if width == 0 || height == 0 {
		return false, fmt.Errorf("%w: dimensions %dx%d must be positive", ErrInvalidPlanarReflection, width, height)
	}
	if dev == nil || dev.IsLost() {
		return false, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if p.cx != nil && p.cx.Disposed() {
		return false, fmt.Errorf("%w: owning scope is disposed", ErrInvalidPlanarReflection)
	}
	nextReflW := planarScaledDim(width, p.scale)
	nextReflH := planarScaledDim(height, p.scale)
	resized, err := p.rt.Resize(dev, nextReflW, nextReflH)
	if err != nil {
		return false, err
	}
	p.width = width
	p.height = height
	if resized {
		p.retireAllCachedBGs()
	}
	return resized, nil
}

// BeginReflectionPass computes the reflected camera across plane (applying any
// ClipBias to the oblique clip plane), uploads it to [PlanarReflectionPass.CameraBuffer],
// and begins a render pass targeting the offscreen reflection [RenderTexture].
//
// Returns (nil, false, nil) without starting a pass when mainCam lies on or
// behind plane, plane is degenerate, or the entire reflected frustum lies behind
// the clip plane. Otherwise the caller renders reflected geometry using
// p.CameraBuffer() at [CameraGroup] and p.ReflectionCullMode() ([gpu.CullFront])
// on its pipelines, then calls pass.End().
func (p *PlanarReflectionPass) BeginReflectionPass(
	rec RenderPassTarget,
	mainCam *scene3d.Camera,
	plane math3d.Plane,
	clearColor core.Color,
) (*gpu.RenderPass, bool, error) {
	if err := p.checkReady(); err != nil {
		return nil, false, err
	}
	if isNilPassTarget(rec) {
		return nil, false, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil render pass target"}
	}
	if mainCam == nil {
		return nil, false, fmt.Errorf("%w: nil camera", ErrInvalidPlanarReflection)
	}

	camCopy := *mainCam
	if !camCopy.Projection.HasCustomMatrix {
		camCopy.Projection.ReversedZ = p.reversedZ
	}
	rc, ok := camCopy.ReflectAcrossPlane(plane)
	if !ok {
		p.hasReflCam = false
		return nil, false, nil
	}

	if p.clipBias != 0 {
		// Clamp negative ClipBias so the biased clip plane stays strictly on the
		// visible side of the reflected eye (biased.SignedDist(reflPos) < -1e-5)
		// even when the camera skims closer than |ClipBias| to the water/mirror plane.
		effectiveBias := p.clipBias
		if effectiveBias < 0 {
			dist := rc.Plane.SignedDist(camCopy.Pos)
			margin := max(dist*0.1, 2e-5)
			minBias := -(dist - margin)
			if minBias > 0 {
				minBias = 0
			}
			if effectiveBias < minBias {
				effectiveBias = minBias
			}
		}
		if effectiveBias != 0 {
			biased := rc.Plane
			biased.D -= effectiveBias
			if invView, invOK := rc.View.Inverse(); invOK {
				pv := math3d.Vec4{X: biased.Normal.X, Y: biased.Normal.Y, Z: biased.Normal.Z, W: biased.D}
				biasedView := invView.Transpose().MulVec4(pv)
				if !obliquePlaneIntersectsProj(rc.Proj, biasedView, camCopy.Projection.ReversedZ) {
					p.hasReflCam = false
					return nil, false, nil
				}
				rc.ClipPlaneView = biasedView
				rc.ObliqueProj = math3d.ObliqueProjection(rc.Proj, biasedView, camCopy.Projection.ReversedZ)
				rc.ViewProj = rc.ObliqueProj.Mul(rc.View)
				rc.Camera.Projection.CustomMatrix = rc.ObliqueProj
			}
		}
	}

	p.camBuf.Write(CameraUniform{
		View:     rc.View,
		Proj:     rc.ObliqueProj,
		ViewProj: rc.ViewProj,
		Eye:      rc.Eye,
	})
	p.reflCam = rc
	p.hasReflCam = true

	desc := p.rt.PassDesc(p.label+".refl", clearColor, ClearDepth(p.reversedZ))
	pass := rec.BeginRenderPass(desc)
	if pass == nil {
		return nil, false, fmt.Errorf("%w: failed to begin reflection render pass", ErrInvalidPlanarReflection)
	}
	return pass, true, nil
}

func (p *PlanarReflectionPass) allocDrawSlot() (uint64, error) {
	if p.drawNext >= p.drawCap {
		if !p.frameStarted {
			p.drawNext = 0
		} else {
			newCap := p.drawCap * 2
			newBytes := uint64(newCap) * p.drawStride
			newScope := childScope(p.cx)
			newBuf, err := p.dev.CreateBuffer(newScope, gpu.BufferDesc{
				Label:    p.label + ".draw.u",
				Size:     newBytes,
				Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
				Retained: p.retained,
			})
			if err != nil {
				disposeScope(newScope)
				return 0, err
			}
			oldBuf, oldScope, oldBytes := p.drawBuf, p.drawScope, uint64(p.drawCap)*p.drawStride
			p.drawBuf = newBuf
			p.drawScope = newScope
			p.drawCap = newCap
			updateGPUResource(p.drawTrackID, GPUResource{
				Label: p.label + ".draw.u",
				Kind:  GPUResourceBuffer,
				Bytes: newBytes,
				Owner: planarReflectionResourceOwner,
			})
			p.retireAllCachedBGs()
			p.retireDrawBuffer(oldBuf, oldScope, oldBytes)
		}
	}
	off := uint64(p.drawNext) * p.drawStride
	p.drawNext++
	return off, nil
}

func obliquePlaneIntersectsProj(proj math3d.Mat4, clipPlaneView math3d.Vec4, reversedZ bool) bool {
	if !finite(clipPlaneView.X) || !finite(clipPlaneView.Y) || !finite(clipPlaneView.Z) || !finite(clipPlaneView.W) {
		return false
	}
	nLen := math3d.Vec3{X: clipPlaneView.X, Y: clipPlaneView.Y, Z: clipPlaneView.Z}.Len()
	if !finite(nLen) || nLen <= 1e-6 {
		return false
	}
	invN := 1 / nLen
	c := math3d.Vec4{
		X: clipPlaneView.X * invN,
		Y: clipPlaneView.Y * invN,
		Z: clipPlaneView.Z * invN,
		W: clipPlaneView.W * invN,
	}
	invP, ok := proj.Inverse()
	if !ok {
		return false
	}
	cNDC := invP.Transpose().MulVec4(c)
	if !finite(cNDC.X) || !finite(cNDC.Y) || !finite(cNDC.Z) || !finite(cNDC.W) {
		return false
	}
	if (!reversedZ && cNDC.Z <= 1e-6) || (reversedZ && cNDC.Z >= -1e-6) {
		return false
	}
	farZ := float32(1)
	if reversedZ {
		farZ = 0
	}
	maxFar := float32(math.Abs(float64(cNDC.X))+math.Abs(float64(cNDC.Y))) + farZ*cNDC.Z + cNDC.W
	return finite(maxFar) && maxFar > 1e-6
}

func (p *PlanarReflectionPass) bindGroupFor(reflTex, normalTex *gpu.Texture, normalSamp *gpu.Sampler) (*gpu.BindGroup, error) {
	key := reflectorBGKey{reflTex: reflTex, normalTex: normalTex, normalSamp: normalSamp}
	if entry, ok := p.cachedBGs[key]; ok {
		if entry.bg.Valid() {
			return entry.bg, nil
		}
		p.retireBG(entry)
		delete(p.cachedBGs, key)
	}
	p.pruneInvalidBGs()
	owner := childScope(p.cx)
	bg, err := p.dev.CreateBindGroupDesc(owner, gpu.BindGroupDesc{
		Label:  p.label + ".reflector.bg",
		Layout: p.layout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: p.drawBuf, Size: reflectorUniformSize},
			{Binding: 1, Texture: reflTex},
			{Binding: 2, Sampler: p.linearClampSamp},
			{Binding: 3, Texture: normalTex},
			{Binding: 4, Sampler: normalSamp},
		},
	})
	if err != nil {
		disposeScope(owner)
		return nil, err
	}
	p.cachedBGs[key] = reflectorCachedBG{bg: bg, owner: owner}
	return bg, nil
}

// DrawReflector draws mesh at worldMat inside an active main-pass render pass,
// sampling p's planar reflection texture using screen-space projective UVs with
// optional normal-map distortion, tint, roughness fade, and Schlick Fresnel.
func (p *PlanarReflectionPass) DrawReflector(
	pass *gpu.RenderPass,
	mainCam *scene3d.Camera,
	mesh *GPUMesh,
	worldMat math3d.Mat4,
	opts ReflectorOptions,
) error {
	if err := p.checkReady(); err != nil {
		return err
	}
	if pass == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil render pass"}
	}
	if mainCam == nil {
		return fmt.Errorf("%w: nil camera", ErrInvalidPlanarReflection)
	}
	if mesh == nil || !mesh.Valid() {
		return fmt.Errorf("%w: invalid reflector mesh", ErrInvalidPlanarReflection)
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

	reflTex := p.rt.Texture()
	if reflTex == nil || !reflTex.Valid() {
		return fmt.Errorf("%w: reflection texture is not valid", ErrInvalidPlanarReflection)
	}
	normalTex := p.fallbackNormTex
	hasNormal := float32(0)
	if normOpts.NormalMap != nil {
		normalTex = normOpts.NormalMap.Texture()
		hasNormal = 1
	}
	normalSamp := p.linearRepeatSamp
	if normOpts.NormalSampler != nil {
		normalSamp = normOpts.NormalSampler.Sampler()
	}

	off, err := p.allocDrawSlot()
	if err != nil {
		return err
	}
	bg, err := p.bindGroupFor(reflTex, normalTex, normalSamp)
	if err != nil {
		return err
	}

	camCopy := *mainCam
	if !camCopy.Projection.HasCustomMatrix {
		camCopy.Projection.ReversedZ = p.reversedZ
	}
	vp := camCopy.ViewProj()
	eye := camCopy.Eye()

	buf := p.scratch[:]
	postPutMat4(buf, 0, vp)
	postPutMat4(buf, 64, worldMat)
	// Normal matrix columns padded to vec4 (offsets 128, 144, 160).
	c0, c1, c2 := normalMat.Col(0), normalMat.Col(1), normalMat.Col(2)
	postPutFloat32(buf, 128, c0.X)
	postPutFloat32(buf, 132, c0.Y)
	postPutFloat32(buf, 136, c0.Z)
	postPutFloat32(buf, 140, 0)
	postPutFloat32(buf, 144, c1.X)
	postPutFloat32(buf, 148, c1.Y)
	postPutFloat32(buf, 152, c1.Z)
	postPutFloat32(buf, 156, 0)
	postPutFloat32(buf, 160, c2.X)
	postPutFloat32(buf, 164, c2.Y)
	postPutFloat32(buf, 168, c2.Z)
	postPutFloat32(buf, 172, 0)

	postPutFloat32(buf, 176, eye.X)
	postPutFloat32(buf, 180, eye.Y)
	postPutFloat32(buf, 184, eye.Z)
	postPutFloat32(buf, 188, eye.W)

	postPutFloat32(buf, 192, normOpts.Tint.X)
	postPutFloat32(buf, 196, normOpts.Tint.Y)
	postPutFloat32(buf, 200, normOpts.Tint.Z)
	postPutFloat32(buf, 204, normOpts.Reflectivity)

	postPutFloat32(buf, 208, normOpts.BaseColor.X)
	postPutFloat32(buf, 212, normOpts.BaseColor.Y)
	postPutFloat32(buf, 216, normOpts.BaseColor.Z)
	postPutFloat32(buf, 220, normOpts.Opacity)

	postPutFloat32(buf, 224, normOpts.Roughness)
	postPutFloat32(buf, 228, normOpts.RoughnessFade)
	postPutFloat32(buf, 232, normOpts.FresnelPower)
	postPutFloat32(buf, 236, normOpts.FresnelF0)

	postPutFloat32(buf, 240, normOpts.Distortion)
	postPutFloat32(buf, 244, hasNormal)
	postPutFloat32(buf, 248, normOpts.NormalUVScale.X)
	postPutFloat32(buf, 252, normOpts.NormalUVScale.Y)

	postPutFloat32(buf, 256, normOpts.NormalUVOffset.X)
	postPutFloat32(buf, 260, normOpts.NormalUVOffset.Y)
	postPutFloat32(buf, 264, 0)
	postPutFloat32(buf, 268, 0)

	p.dev.WriteBuffer(p.drawBuf, off, buf)
	pass.SetPipeline(p.pipe)
	pass.SetBindGroup(0, bg, uint32(off))
	mesh.Draw(pass)
	return nil
}

// Close releases all GPU resources owned by p and removes its entries from
// [Resources]. It is safe to call on a nil receiver or more than once.
func (p *PlanarReflectionPass) Close() error {
	if p == nil || p.closed {
		return nil
	}
	p.closed = true
	p.hasReflCam = false

	var err error
	for k, entry := range p.cachedBGs {
		err = errors.Join(err, entry.close())
		delete(p.cachedBGs, k)
	}
	err = errors.Join(err, p.flushRetired())
	if p.drawTrackID != 0 {
		untrackGPUResource(p.drawTrackID)
		p.drawTrackID = 0
	}
	p.trackedBase.release()

	err = errors.Join(err, postCloseAll(
		p.drawBuf,
		p.pipe,
		p.layout,
		p.fallbackNormTex,
		p.linearRepeatSamp,
		p.linearClampSamp,
		p.camBuf,
		p.rt,
	))
	p.drawBuf = nil
	p.pipe = nil
	p.layout = nil
	p.fallbackNormTex = nil
	p.linearRepeatSamp = nil
	p.linearClampSamp = nil
	p.camBuf = nil
	p.rt = nil
	p.dev = nil

	disposeScope(p.drawScope)
	p.drawScope = nil
	disposeScope(p.baseScope)
	p.baseScope = nil
	return err
}
